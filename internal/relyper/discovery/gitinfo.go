// Relyper-owned: reads where an app's code comes from out of a Git checkout
// (remote URL, branch, commit). The .git directory belongs to the backed-up
// host and is untrusted: it is only parsed, never handed to the git binary
// (a repository's config can make git run commands), and every read is
// size-limited.
package discovery

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/hex"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// GitSource is the Git checkout an app (or one of its services) is built
// from. It never holds credentials: they are removed from the remote URL.
type GitSource struct {
	// Service is the service built from the checkout; empty when the
	// checkout belongs to the whole app (a compose directory).
	Service string `json:"service,omitempty"`
	// Path is the checkout on the host.
	Path   string `json:"path"`
	URL    string `json:"url,omitempty"`
	Branch string `json:"branch,omitempty"`
	Commit string `json:"commit,omitempty"`
	// Subject, Author (name only) and CommitTime describe the commit when
	// its object could be read.
	Subject    string `json:"subject,omitempty"`
	Author     string `json:"author,omitempty"`
	CommitTime string `json:"commit_time,omitempty"`
	// UpdatedAt is when the checkout last changed (fetch or checkout),
	// taken from the file times in .git.
	UpdatedAt string `json:"updated_at,omitempty"`
}

const gitReadLimit = 1 << 20

var shaRe = regexp.MustCompile(`^[0-9a-f]{40}$`)

// ReadGit reads the Git checkout in dir (a directory with .git). It returns
// nil when dir is no checkout or holds neither a commit nor a remote.
func ReadGit(dir string) *GitSource {
	gd := filepath.Join(dir, ".git")
	st, err := os.Stat(gd)
	if err != nil {
		return nil
	}
	if !st.IsDir() {
		// A worktree or submodule: ".git" is a file "gitdir: <path>".
		b := readSmall(gd, 4096)
		p, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "gitdir:")
		if !ok {
			return nil
		}
		p = strings.TrimSpace(p)
		if !filepath.IsAbs(p) {
			p = filepath.Join(dir, p)
		}
		if st, err := os.Stat(p); err != nil || !st.IsDir() {
			return nil
		}
		gd = p
	}
	g := &GitSource{}
	head := strings.TrimSpace(string(readSmall(filepath.Join(gd, "HEAD"), 4096)))
	if ref, ok := strings.CutPrefix(head, "ref:"); ok {
		ref = strings.TrimSpace(ref)
		g.Branch = strings.TrimPrefix(ref, "refs/heads/")
		g.Commit = resolveRef(gd, ref)
	} else if shaRe.MatchString(head) {
		g.Commit = head
	}
	g.URL = cleanGitURL(remoteURL(readSmall(filepath.Join(gd, "config"), 64<<10)))
	fetchURL, fetchBranch := fetchHead(gd, g.Commit)
	if g.URL == "" {
		g.URL = fetchURL
	}
	if g.Branch == "" {
		g.Branch = fetchBranch
	}
	if g.Branch == "" && g.Commit != "" {
		g.Branch = branchOf(gd, g.Commit)
	}
	if g.Commit == "" && g.URL == "" {
		return nil
	}
	if g.Commit != "" {
		if body := readObject(gd, g.Commit); body != nil {
			g.Author, g.CommitTime, g.Subject = parseCommit(body)
		}
	}
	var latest time.Time
	for _, f := range []string{"FETCH_HEAD", "HEAD", "ORIG_HEAD", "index"} {
		if st, err := os.Stat(filepath.Join(gd, f)); err == nil && st.ModTime().After(latest) {
			latest = st.ModTime()
		}
	}
	if !latest.IsZero() {
		g.UpdatedAt = latest.UTC().Format(time.RFC3339)
	}
	return g
}

func readSmall(name string, limit int64) []byte {
	f, err := os.Open(name)
	if err != nil {
		return nil
	}
	defer f.Close()
	b, _ := io.ReadAll(io.LimitReader(f, limit))
	return b
}

// resolveRef returns the commit a ref points to (loose ref or packed-refs).
func resolveRef(gd, ref string) string {
	if strings.Contains(ref, "..") || !strings.HasPrefix(ref, "refs/") {
		return ""
	}
	if s := strings.TrimSpace(string(readSmall(filepath.Join(gd, filepath.FromSlash(ref)), 4096))); shaRe.MatchString(s) {
		return s
	}
	for _, l := range strings.Split(string(readSmall(filepath.Join(gd, "packed-refs"), gitReadLimit)), "\n") {
		if sha, name, ok := strings.Cut(strings.TrimSpace(l), " "); ok && name == ref && shaRe.MatchString(sha) {
			return sha
		}
	}
	return ""
}

// branchOf names a branch (local, else remote) that points at commit, for
// a detached HEAD.
func branchOf(gd, commit string) string {
	remote := ""
	for _, l := range strings.Split(string(readSmall(filepath.Join(gd, "packed-refs"), gitReadLimit)), "\n") {
		sha, name, ok := strings.Cut(strings.TrimSpace(l), " ")
		if !ok || sha != commit {
			continue
		}
		if b, ok := strings.CutPrefix(name, "refs/heads/"); ok {
			return b
		}
		if b, ok := strings.CutPrefix(name, "refs/remotes/origin/"); ok && b != "HEAD" && remote == "" {
			remote = b
		}
	}
	for _, base := range []string{"refs/heads", "refs/remotes/origin"} {
		ents, _ := os.ReadDir(filepath.Join(gd, filepath.FromSlash(base)))
		for _, e := range ents {
			if e.Type().IsRegular() && e.Name() != "HEAD" && strings.TrimSpace(string(readSmall(filepath.Join(gd, filepath.FromSlash(base), e.Name()), 4096))) == commit {
				if base == "refs/heads" {
					return e.Name()
				}
				if remote == "" {
					remote = e.Name()
				}
			}
		}
	}
	return remote
}

var remoteSection = regexp.MustCompile(`^\[remote\s+"([^"]+)"\]$`)

// remoteURL returns the URL of the remote "origin", else of the first remote.
func remoteURL(cfg []byte) string {
	section, first, origin := "", "", ""
	for _, l := range strings.Split(string(cfg), "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "[") {
			section = ""
			if m := remoteSection.FindStringSubmatch(l); m != nil {
				section = m[1]
			}
			continue
		}
		if section == "" {
			continue
		}
		k, v, ok := strings.Cut(l, "=")
		if !ok || strings.TrimSpace(k) != "url" {
			continue
		}
		v = strings.Trim(strings.TrimSpace(v), `"`)
		if section == "origin" && origin == "" {
			origin = v
		}
		if first == "" {
			first = v
		}
	}
	if origin != "" {
		return origin
	}
	return first
}

var fetchLine = regexp.MustCompile(`^([0-9a-f]{40})\t(not-for-merge)?\t(?:branch '([^']+)' of )?(.+)$`)

// fetchHead reads the URL and branch of the last fetch (Easypanel fetches
// without a named remote, so .git/config may have none).
func fetchHead(gd, commit string) (string, string) {
	u, branch := "", ""
	for _, l := range strings.Split(string(readSmall(filepath.Join(gd, "FETCH_HEAD"), 64<<10)), "\n") {
		m := fetchLine.FindStringSubmatch(strings.TrimRight(l, "\r"))
		if m == nil {
			continue
		}
		if u == "" {
			u = cleanGitURL(strings.TrimSpace(m[4]))
		}
		if branch == "" && m[3] != "" && (m[1] == commit || (commit == "" && m[2] == "")) {
			branch = m[3]
		}
	}
	return u, branch
}

// cleanGitURL removes credentials (user:token@, tokens in the query) from a
// remote URL. An scp-like address (git@host:path) keeps its user name,
// which is no secret.
func cleanGitURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.ContainsAny(raw, "\n\r\t ") {
		return ""
	}
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" {
			return ""
		}
		u.User = nil
		u.RawQuery, u.Fragment = "", ""
		return u.String()
	}
	if at := strings.Index(raw, "@"); at >= 0 {
		user := raw[:at]
		if strings.ContainsAny(user, ":/") {
			return ""
		}
	}
	return raw
}

// readObject returns the body of a commit object, loose or in a pack
// (undeltified; commits are rarely stored as deltas). nil if not found.
func readObject(gd, sha string) []byte {
	if !shaRe.MatchString(sha) {
		return nil
	}
	if f, err := os.Open(filepath.Join(gd, "objects", sha[:2], sha[2:])); err == nil {
		defer f.Close()
		b := inflate(f)
		if h, body, ok := bytes.Cut(b, []byte{0}); ok && bytes.HasPrefix(h, []byte("commit ")) {
			return body
		}
		return nil
	}
	want, _ := hex.DecodeString(sha)
	idxs, _ := filepath.Glob(filepath.Join(gd, "objects", "pack", "pack-*.idx"))
	for _, idx := range idxs {
		off, ok := packOffset(idx, want)
		if !ok {
			continue
		}
		return packObject(strings.TrimSuffix(idx, ".idx")+".pack", off)
	}
	return nil
}

func inflate(r io.Reader) []byte {
	z, err := zlib.NewReader(r)
	if err != nil {
		return nil
	}
	defer z.Close()
	b, _ := io.ReadAll(io.LimitReader(z, 64<<10))
	return b
}

// packOffset looks an object up in a version 2 pack index.
func packOffset(idx string, want []byte) (int64, bool) {
	f, err := os.Open(idx)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	var hdr [8]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil || !bytes.Equal(hdr[:], []byte{0xff, 't', 'O', 'c', 0, 0, 0, 2}) {
		return 0, false
	}
	var fan [256]uint32
	if err := binary.Read(f, binary.BigEndian, &fan); err != nil {
		return 0, false
	}
	n := int64(fan[255])
	lo := int64(0)
	if want[0] > 0 {
		lo = int64(fan[want[0]-1])
	}
	hi := int64(fan[want[0]])
	if hi > n || lo > hi || n > 1<<28 {
		return 0, false
	}
	const names = 8 + 256*4
	name := make([]byte, 20)
	for lo < hi {
		mid := (lo + hi) / 2
		if _, err := f.ReadAt(name, names+mid*20); err != nil {
			return 0, false
		}
		switch c := bytes.Compare(name, want); {
		case c == 0:
			var o [4]byte
			offs := names + n*20 + n*4
			if _, err := f.ReadAt(o[:], offs+mid*4); err != nil {
				return 0, false
			}
			v := binary.BigEndian.Uint32(o[:])
			if v&0x80000000 == 0 {
				return int64(v), true
			}
			var big [8]byte
			if _, err := f.ReadAt(big[:], offs+n*4+int64(v&0x7fffffff)*8); err != nil {
				return 0, false
			}
			return int64(binary.BigEndian.Uint64(big[:])), true
		case c < 0:
			lo = mid + 1
		default:
			hi = mid
		}
	}
	return 0, false
}

// packObject reads a commit object at off in a pack file.
func packObject(pack string, off int64) []byte {
	f, err := os.Open(pack)
	if err != nil {
		return nil
	}
	defer f.Close()
	if _, err := f.Seek(off, io.SeekStart); err != nil {
		return nil
	}
	r := bufio.NewReader(f)
	c, err := r.ReadByte()
	if err != nil || (c>>4)&7 != 1 { // 1 = commit
		return nil
	}
	for i := 0; c&0x80 != 0; i++ {
		if c, err = r.ReadByte(); err != nil || i > 8 {
			return nil
		}
	}
	return inflate(r)
}

// parseCommit returns author name, author time (RFC 3339) and subject.
func parseCommit(body []byte) (string, string, string) {
	head, msg, _ := strings.Cut(string(body), "\n\n")
	author, when := "", ""
	for _, l := range strings.Split(head, "\n") {
		rest, ok := strings.CutPrefix(l, "author ")
		if !ok {
			continue
		}
		lt := strings.LastIndex(rest, " <")
		gt := strings.LastIndex(rest, "> ")
		if lt < 0 || gt < lt {
			break
		}
		author = strings.TrimSpace(rest[:lt])
		f := strings.Fields(rest[gt+2:])
		if len(f) >= 1 {
			if sec, err := strconv.ParseInt(f[0], 10, 64); err == nil {
				t := time.Unix(sec, 0).UTC()
				if len(f) >= 2 {
					if loc, ok := gitZone(f[1]); ok {
						t = t.In(loc)
					}
				}
				when = t.Format(time.RFC3339)
			}
		}
		break
	}
	subject, _, _ := strings.Cut(strings.TrimSpace(msg), "\n")
	return clip(author, 100), when, clip(strings.TrimSpace(subject), 200)
}

func gitZone(z string) (*time.Location, bool) {
	if len(z) != 5 || (z[0] != '+' && z[0] != '-') {
		return nil, false
	}
	h, err1 := strconv.Atoi(z[1:3])
	m, err2 := strconv.Atoi(z[3:5])
	if err1 != nil || err2 != nil {
		return nil, false
	}
	off := h*3600 + m*60
	if z[0] == '-' {
		off = -off
	}
	return time.FixedZone(z, off), true
}

func clip(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
