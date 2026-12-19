// Relyper-owned file (not part of upstream Backrest).

//go:build linux

package livetransfer

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// treeSentBytes returns, for every TCP socket held by root or one of its
// descendants, the bytes the peer has acknowledged (tcpi_bytes_acked), keyed
// by socket inode. Acknowledged bytes have reached the storage server, so
// their sum is what the backup has really sent, whichever process does the
// sending (restic itself, rclone for rclone: repositories, ssh for sftp:).
func treeSentBytes(root int) (map[uint64]uint64, error) {
	inodes := socketInodes(processTree(root))
	out := make(map[uint64]uint64, len(inodes))
	if len(inodes) == 0 {
		// Still probe once so an unsupported kernel is reported as such.
		if _, err := tcpAcked(unix.AF_INET); err != nil {
			return nil, err
		}
		return out, nil
	}
	for _, family := range []uint8{unix.AF_INET, unix.AF_INET6} {
		acked, err := tcpAcked(family)
		if err != nil {
			if family == unix.AF_INET6 {
				continue // IPv6 may be disabled
			}
			return nil, err
		}
		for ino, n := range acked {
			if _, ok := inodes[ino]; ok {
				out[ino] = n
			}
		}
	}
	return out, nil
}

// processTree returns root and all its descendants found in /proc.
func processTree(root int) []int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return []int{root}
	}
	children := map[int][]int{}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		b, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		if ppid, ok := parsePPID(string(b)); ok {
			children[ppid] = append(children[ppid], pid)
		}
	}
	tree := []int{root}
	for i := 0; i < len(tree); i++ {
		tree = append(tree, children[tree[i]]...)
	}
	return tree
}

// parsePPID reads the parent pid from a /proc/<pid>/stat line. The command
// name in parentheses may contain spaces, so parse after the last ')'.
func parsePPID(stat string) (int, bool) {
	i := strings.LastIndexByte(stat, ')')
	if i < 0 {
		return 0, false
	}
	fields := strings.Fields(stat[i+1:])
	if len(fields) < 2 {
		return 0, false
	}
	ppid, err := strconv.Atoi(fields[1])
	return ppid, err == nil
}

// socketInodes returns the inodes of the sockets open in the given processes.
func socketInodes(pids []int) map[uint64]struct{} {
	out := map[uint64]struct{}{}
	for _, pid := range pids {
		dir := "/proc/" + strconv.Itoa(pid) + "/fd"
		fds, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, fd := range fds {
			target, err := os.Readlink(dir + "/" + fd.Name())
			if err != nil || !strings.HasPrefix(target, "socket:[") {
				continue
			}
			ino, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimPrefix(target, "socket:["), "]"), 10, 64)
			if err == nil {
				out[ino] = struct{}{}
			}
		}
	}
	return out
}

const (
	sizeofInetDiagReqV2 = 56
	sizeofInetDiagMsg   = 72
	inetDiagInfo        = 2 // INET_DIAG_INFO
)

var errNoSockDiag = errors.New("socket statistics (sock_diag) not available")

// tcpAcked dumps all TCP sockets of one address family in this network
// namespace over NETLINK_SOCK_DIAG and returns bytes_acked per inode.
func tcpAcked(family uint8) (map[uint64]uint64, error) {
	fd, err := unix.Socket(unix.AF_NETLINK, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, unix.NETLINK_SOCK_DIAG)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errNoSockDiag, err)
	}
	defer unix.Close(fd)
	_ = unix.SetsockoptTimeval(fd, unix.SOL_SOCKET, unix.SO_RCVTIMEO, &unix.Timeval{Sec: 2})

	req := make([]byte, unix.NLMSG_HDRLEN+sizeofInetDiagReqV2)
	ne := binary.NativeEndian
	ne.PutUint32(req[0:], uint32(len(req)))
	ne.PutUint16(req[4:], unix.SOCK_DIAG_BY_FAMILY)
	ne.PutUint16(req[6:], unix.NLM_F_REQUEST|unix.NLM_F_DUMP)
	ne.PutUint32(req[8:], 1) // sequence
	body := req[unix.NLMSG_HDRLEN:]
	body[0] = family
	body[1] = unix.IPPROTO_TCP
	body[2] = 1 << (inetDiagInfo - 1)  // ask for tcp_info
	ne.PutUint32(body[4:], 0xffffffff) // all states
	if err := unix.Sendto(fd, req, 0, &unix.SockaddrNetlink{Family: unix.AF_NETLINK}); err != nil {
		return nil, fmt.Errorf("%w: %v", errNoSockDiag, err)
	}

	out := map[uint64]uint64{}
	buf := make([]byte, 64*1024)
	for {
		n, _, err := unix.Recvfrom(fd, buf, 0)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", errNoSockDiag, err)
		}
		msgs, err := syscall.ParseNetlinkMessage(buf[:n])
		if err != nil {
			return nil, fmt.Errorf("%w: %v", errNoSockDiag, err)
		}
		for _, msg := range msgs {
			switch msg.Header.Type {
			case unix.NLMSG_DONE:
				return out, nil
			case unix.NLMSG_ERROR:
				code := int32(0)
				if len(msg.Data) >= 4 {
					code = int32(ne.Uint32(msg.Data))
				}
				return nil, fmt.Errorf("%w: netlink error %d", errNoSockDiag, -code)
			case unix.SOCK_DIAG_BY_FAMILY:
				if ino, acked, ok := parseDiagMsg(msg.Data); ok {
					out[ino] = acked
				}
			}
		}
	}
}

// parseDiagMsg reads the inode and tcpi_bytes_acked of one inet_diag_msg.
func parseDiagMsg(data []byte) (inode uint64, acked uint64, ok bool) {
	if len(data) < sizeofInetDiagMsg {
		return 0, 0, false
	}
	ne := binary.NativeEndian
	inode = uint64(ne.Uint32(data[68:72]))
	attrs := data[sizeofInetDiagMsg:]
	for len(attrs) >= unix.SizeofRtAttr {
		l := int(ne.Uint16(attrs[0:2]))
		typ := ne.Uint16(attrs[2:4])
		if l < unix.SizeofRtAttr || l > len(attrs) {
			break
		}
		if typ == inetDiagInfo {
			payload := attrs[unix.SizeofRtAttr:l]
			off := int(unsafe.Offsetof(unix.TCPInfo{}.Bytes_acked))
			if len(payload) >= off+8 {
				return inode, ne.Uint64(payload[off : off+8]), true
			}
			return inode, 0, false
		}
		step := (l + unix.RTA_ALIGNTO - 1) &^ (unix.RTA_ALIGNTO - 1)
		if step > len(attrs) {
			break
		}
		attrs = attrs[step:]
	}
	return inode, 0, false
}
