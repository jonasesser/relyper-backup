// Relyper-owned file (not part of upstream Backrest).

//go:build linux

package livetransfer

import (
	"io"
	"net"
	"os"
	"testing"
	"time"
)

// TestTreeSentBytesSeesOwnUpload sends 1 MiB over a loopback TCP connection
// from this process and expects the acknowledged bytes to show up.
func TestTreeSentBytesSeesOwnUpload(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err == nil {
			io.Copy(io.Discard, c)
			c.Close()
		}
	}()
	c, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.Write(make([]byte, 1<<20)); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		got, err := treeSentBytes(os.Getpid())
		if err != nil {
			t.Skipf("sock_diag not available here: %v", err)
		}
		var sum uint64
		for _, n := range got {
			sum += n
		}
		if sum >= 1<<20 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("sent bytes = %d, want >= %d (%v)", sum, 1<<20, got)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestParsePPID(t *testing.T) {
	ppid, ok := parsePPID("123 (rclone serve) S 77 123 1 0")
	if !ok || ppid != 77 {
		t.Fatalf("got %d %v", ppid, ok)
	}
}
