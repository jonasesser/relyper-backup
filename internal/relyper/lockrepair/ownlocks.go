// Relyper-owned file (not part of upstream Backrest).

package lockrepair

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	v1 "github.com/garethgeorge/backrest/gen/go/v1"
	"github.com/garethgeorge/backrest/internal/orchestrator/repo"
	"go.uber.org/zap"
)

// hostsFile lists the host names (in Docker: container IDs) this instance
// ran under, newest last. A restic lock records the host name of the
// process; after a redeploy the old container is gone, but restic treats its
// locks as alive for 30 minutes, so every forget in that time failed
// (relyper #101).
const hostsFile = "relyper-hosts.json"

const keepHosts = 50

// recordHost adds the current host name to the list in dataDir and returns
// the earlier host names (without the current one).
func recordHost(dataDir, current string) map[string]bool {
	path := filepath.Join(dataDir, hostsFile)
	var hosts []string
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &hosts)
	}
	prev := map[string]bool{}
	var keep []string
	for _, h := range hosts {
		if h != "" && h != current && !prev[h] {
			prev[h] = true
			keep = append(keep, h)
		}
	}
	keep = append(keep, current)
	if len(keep) > keepHosts {
		keep = keep[len(keep)-keepHosts:]
	}
	if b, err := json.Marshal(keep); err == nil {
		tmp := path + ".tmp"
		if os.WriteFile(tmp, b, 0o600) == nil {
			_ = os.Rename(tmp, path)
		}
	}
	return prev
}

// PreviousHosts returns the host names of earlier containers of this
// instance, as recorded in dataDir.
func PreviousHosts(dataDir, current string) map[string]bool {
	var hosts []string
	if b, err := os.ReadFile(filepath.Join(dataDir, hostsFile)); err == nil {
		_ = json.Unmarshal(b, &hosts)
	}
	prev := map[string]bool{}
	for _, h := range hosts {
		if h != "" && h != current {
			prev[h] = true
		}
	}
	return prev
}

// RepoOrchestrators is the part of the orchestrator ClearOwnLocks needs.
type RepoOrchestrators interface {
	Config() *v1.Config
	GetRepoOrchestrator(repoID string) (*repo.RepoOrchestrator, error)
}

// ClearOwnLocks removes, in every repository of this instance, locks that
// all come from earlier containers of this instance. A repository that also
// has a lock from anywhere else (another server, this container) is left
// alone; restic removes those locks itself once they are stale.
func ClearOwnLocks(ctx context.Context, orch RepoOrchestrators, previous map[string]bool) {
	if len(previous) == 0 {
		return
	}
	for _, r := range orch.Config().GetRepos() {
		if r.GetOriginInstanceId() != "" && r.GetOriginInstanceId() != orch.Config().GetInstance() {
			continue // managed by another instance
		}
		ro, err := orch.GetRepoOrchestrator(r.GetId())
		if err != nil {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		removed, err := ro.RemoveLocksOfHosts(cctx, previous)
		cancel()
		if err != nil {
			zap.S().Warnf("relyper: look for locks of earlier containers in repo %q: %v", r.GetId(), err)
			continue
		}
		if len(removed) > 0 {
			var desc []string
			for _, l := range removed {
				desc = append(desc, l.Hostname+" pid "+itoa(l.PID)+" since "+l.Time.UTC().Format(time.RFC3339))
			}
			zap.S().Infof("relyper: removed %d lock(s) of earlier containers of this instance in repo %q: %s", len(removed), r.GetId(), strings.Join(desc, ", "))
		}
	}
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}
