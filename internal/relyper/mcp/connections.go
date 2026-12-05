// relyper: Relyper Backup addition, not part of upstream Backrest.

package mcp

import (
	"errors"
	"regexp"
	"strconv"
	"strings"

	v1 "github.com/garethgeorge/backrest/gen/go/v1"
)

// maxConnectionsLimit caps max_connections; restic and rclone accept more,
// but no storage needs it and a typo should not open hundreds of sessions.
const maxConnectionsLimit = 64

// connectionsFlagRe matches restic's per-backend connection option.
var connectionsFlagRe = regexp.MustCompile(`^--option=[a-z0-9]+\.connections=(\d+)$`)

// connectionBackends are the restic backends with a "connections" option.
var connectionBackends = map[string]bool{"sftp": true, "s3": true, "b2": true, "rest": true, "azure": true, "gs": true, "swift": true, "rclone": true}

var rcloneURIRe = regexp.MustCompile(`^rclone:([A-Za-z0-9_]+):`)

// ftpRemote returns the rclone remote name when the repository is an FTP
// repository configured through RCLONE_CONFIG_<REMOTE>_* (as the web UI's
// FTP form writes it), else "".
func ftpRemote(r *v1.Repo) string {
	m := rcloneURIRe.FindStringSubmatch(r.Uri)
	if m == nil {
		return ""
	}
	key := "RCLONE_CONFIG_" + strings.ToUpper(m[1]) + "_TYPE="
	for _, e := range r.Env {
		if strings.HasPrefix(e, key) && strings.EqualFold(strings.TrimSpace(e[len(key):]), "ftp") {
			return strings.ToUpper(m[1])
		}
	}
	return ""
}

func ftpConcurrencyKey(remote string) string {
	return "RCLONE_CONFIG_" + remote + "_CONCURRENCY"
}

// maxConnections reads the configured connection limit (0 = backend default).
func maxConnections(r *v1.Repo) int {
	if remote := ftpRemote(r); remote != "" {
		prefix := ftpConcurrencyKey(remote) + "="
		for _, e := range r.Env {
			if strings.HasPrefix(e, prefix) {
				n, _ := strconv.Atoi(strings.TrimSpace(e[len(prefix):]))
				return n
			}
		}
		return 0
	}
	for _, f := range r.Flags {
		if m := connectionsFlagRe.FindStringSubmatch(f); m != nil {
			n, _ := strconv.Atoi(m[1])
			return n
		}
	}
	return 0
}

// applyMaxConnections stores the limit in the repository configuration:
// for FTP repositories as rclone's concurrency of the remote (rclone opens
// at most that many FTP sessions), for other backends as restic's
// <backend>.connections option. n = 0 removes the limit. Any earlier
// connection setting is replaced.
func applyMaxConnections(r *v1.Repo, n int) error {
	if n < 0 || n > maxConnectionsLimit {
		return errors.New("max_connections must be between 0 and " + strconv.Itoa(maxConnectionsLimit))
	}
	var flags []string
	for _, f := range r.Flags {
		if !connectionsFlagRe.MatchString(f) {
			flags = append(flags, f)
		}
	}
	r.Flags = flags
	if remote := ftpRemote(r); remote != "" {
		prefix := ftpConcurrencyKey(remote) + "="
		var env []string
		for _, e := range r.Env {
			if !strings.HasPrefix(e, prefix) {
				env = append(env, e)
			}
		}
		if n > 0 {
			env = append(env, prefix+strconv.Itoa(n))
		}
		r.Env = env
		return nil
	}
	if n == 0 {
		return nil
	}
	t := repoType(r.Uri)
	if !connectionBackends[t] {
		return errors.New("max_connections is not supported for " + t + " repositories")
	}
	r.Flags = append(r.Flags, "--option="+t+".connections="+strconv.Itoa(n))
	return nil
}
