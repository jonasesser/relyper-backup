// Relyper-owned: keep restic's parallel requests below rclone's FTP
// session limit (relyper #127).
package repo

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	v1 "github.com/garethgeorge/backrest/gen/go/v1"
	"github.com/garethgeorge/backrest/pkg/restic"
)

var relyperRcloneRemoteRe = regexp.MustCompile(`^rclone:([A-Za-z0-9_]+):`)

// relyperFTPConcurrency returns rclone's FTP session limit of an rclone FTP
// repository (RCLONE_CONFIG_<REMOTE>_CONCURRENCY, set by the repository
// setting "Max. simultaneous connections"), or 0 when there is none.
func relyperFTPConcurrency(r *v1.Repo) int {
	m := relyperRcloneRemoteRe.FindStringSubmatch(r.GetUri())
	if m == nil {
		return 0
	}
	prefix := "RCLONE_CONFIG_" + strings.ToUpper(m[1]) + "_"
	isFTP, n := false, 0
	for _, e := range r.GetEnv() {
		k, v, ok := strings.Cut(e, "=")
		if !ok || !strings.HasPrefix(k, prefix) {
			continue
		}
		switch k[len(prefix):] {
		case "TYPE":
			isFTP = strings.EqualFold(strings.TrimSpace(v), "ftp")
		case "CONCURRENCY":
			n, _ = strconv.Atoi(strings.TrimSpace(v))
		}
	}
	if !isFTP || n <= 0 {
		return 0
	}
	return n
}

// relyperConnectionOptions limits restic's parallel rclone requests to one
// less than rclone's FTP session limit. rclone's FTP backend deadlocks when
// more requests wait for a session than it may open (its documentation:
// concurrency must be one more than the parallel transfers); restic's
// default of 5 rclone connections against a limit of 3 made uploads hang
// forever. An explicit rclone.connections flag of the repository wins.
func relyperConnectionOptions(r *v1.Repo) []restic.GenericOption {
	n := relyperFTPConcurrency(r)
	if n == 0 {
		return nil
	}
	for _, f := range r.GetFlags() {
		if strings.Contains(f, "rclone.connections") {
			return nil
		}
	}
	conns := n - 1
	if conns < 1 {
		conns = 1
	}
	return []restic.GenericOption{restic.WithFlags("-o", fmt.Sprintf("rclone.connections=%d", conns))}
}
