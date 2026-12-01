// Relyper-owned: a storage limit per repository.
//
// restic has no quota, so Relyper keeps the limits itself (relyper-limits.json
// next to the configuration, so a backup of /config keeps them) and compares
// them with the storage a repository uses: the size of the latest restic
// stats run plus what backups added since then (restic's data_added, before
// compression, so rather too high than too low). From LimitWarnPercent on the
// operator is warned; at the limit, new backups are refused if the operator
// chose so. Forget, prune, check and restore are never blocked: they are how
// space is freed again.
package infra

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	v1 "github.com/garethgeorge/backrest/gen/go/v1"
	"github.com/garethgeorge/backrest/internal/oplog"
)

// LimitsFileName is the file in the config directory that holds the limits.
const LimitsFileName = "relyper-limits.json"

// LimitWarnPercent is the share of the limit from which the operator is warned.
const LimitWarnPercent = 80

// Limit states.
const (
	LimitOK      = "ok"
	LimitWarning = "warning"
	LimitReached = "reached"
)

// RepoLimit is the storage limit of one repository.
type RepoLimit struct {
	Bytes int64 `json:"bytes"`
	// Block refuses new backups once the limit is reached.
	Block bool   `json:"block"`
	By    string `json:"by,omitempty"`
	At    string `json:"at,omitempty"`
}

type limitsFile struct {
	Version int                  `json:"version"`
	Limits  map[string]RepoLimit `json:"limits"`
}

func (s *Service) limitsPath() string {
	if s.s.TagsPath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(s.s.TagsPath), LimitsFileName)
}

// loadLimits reads the limits; a missing file means none.
func (s *Service) loadLimits() (map[string]RepoLimit, error) {
	path := s.limitsPath()
	if path == "" {
		return map[string]RepoLimit{}, nil
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]RepoLimit{}, nil
	}
	if err != nil {
		return nil, err
	}
	var f limitsFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if f.Limits == nil {
		f.Limits = map[string]RepoLimit{}
	}
	return f.Limits, nil
}

// maxLimitBytes keeps limits in a sane range (1 EiB).
const maxLimitBytes = int64(1) << 60

// SetRepoLimit sets the storage limit of a repository; bytes 0 removes it.
func (s *Service) SetRepoLimit(repoID string, bytes int64, block bool, actor string) (*RepoLimit, error) {
	cfg, err := s.cfg()
	if err != nil {
		return nil, err
	}
	found := false
	for _, r := range cfg.Repos {
		found = found || r.Id == repoID
	}
	if !found {
		return nil, fmt.Errorf("repository %q not found", repoID)
	}
	if bytes < 0 || bytes > maxLimitBytes {
		return nil, fmt.Errorf("invalid limit %d", bytes)
	}
	path := s.limitsPath()
	if path == "" {
		return nil, errors.New("no place to store the limits")
	}
	var out *RepoLimit
	s.mu.Lock()
	all, err := s.loadLimits()
	if err == nil {
		if bytes == 0 {
			delete(all, repoID)
		} else {
			l := RepoLimit{Bytes: bytes, Block: block, By: actor, At: fmtTime(time.Now())}
			all[repoID] = l
			out = &l
		}
		var b []byte
		if b, err = json.MarshalIndent(limitsFile{Version: 1, Limits: all}, "", "  "); err == nil {
			tmp := path + ".tmp"
			if err = os.WriteFile(tmp, b, 0o600); err == nil {
				err = os.Rename(tmp, path)
			}
		}
	}
	s.mu.Unlock()
	if err != nil {
		s.record(actor, "limit.set", "error", repoID+": "+err.Error())
		return nil, err
	}
	msg := repoID + ": no limit"
	if out != nil {
		msg = fmt.Sprintf("%s: limit %s, block new backups = %v", repoID, humanSize(bytes), block)
	}
	s.record(actor, "limit.set", "ok", msg)
	return out, nil
}

// limitState compares the used storage with a limit.
func limitState(used int64, l *RepoLimit) string {
	switch {
	case l == nil || l.Bytes <= 0:
		return ""
	case used >= l.Bytes:
		return LimitReached
	case float64(used) >= float64(l.Bytes)*LimitWarnPercent/100:
		return LimitWarning
	}
	return LimitOK
}

// usedStorage is the storage a repository uses: the latest restic stats
// plus what the kept snapshots made after it added. Without a stats run it
// is the sum of what the kept snapshots added. estimated is true whenever
// snapshot sizes were added (they are counted before compression).
type usedStorage struct {
	statsSize int64
	statsAt   int64 // ms; 0 without a stats run
	hasStats  bool
	snaps     [][2]int64 // snapshot time (ms), data added
}

func (u *usedStorage) add(op *v1.Operation) {
	if st := op.GetOperationStats(); st != nil && st.Stats != nil && op.UnixTimeStartMs >= u.statsAt {
		u.statsAt, u.statsSize, u.hasStats = op.UnixTimeStartMs, st.Stats.TotalSize, true
	}
	if is := op.GetOperationIndexSnapshot(); is != nil && !is.Forgot && is.Snapshot != nil && is.Snapshot.Summary != nil {
		u.snaps = append(u.snaps, [2]int64{is.Snapshot.UnixTimeMs, is.Snapshot.Summary.DataAdded})
	}
}

func (u *usedStorage) result() (used int64, estimated bool) {
	used = u.statsSize
	for _, sn := range u.snaps {
		if !u.hasStats || sn[0] > u.statsAt {
			used += sn[1]
			estimated = estimated || sn[1] > 0
		}
	}
	return used, estimated
}

// repoUsed queries the operation log for the storage one repository uses.
func (s *Service) repoUsed(r *v1.Repo) (int64, bool) {
	if s.d.OpLog == nil || r.Guid == "" {
		return 0, false
	}
	var u usedStorage
	_ = s.d.OpLog.Query(oplog.Query{}.SetRepoGUID(r.Guid), func(op *v1.Operation) error {
		u.add(op)
		return nil
	})
	return u.result()
}

// BackupAllowed is the quota gate: it refuses a new backup into a
// repository whose limit is reached and set to block.
func (s *Service) BackupAllowed(repoID string) error {
	limits, err := s.loadLimits()
	if err != nil {
		return nil // a broken limits file must never stop backups
	}
	l, ok := limits[repoID]
	if !ok || !l.Block || l.Bytes <= 0 {
		return nil
	}
	cfg, err := s.cfg()
	if err != nil {
		return nil
	}
	for _, r := range cfg.Repos {
		if r.Id != repoID {
			continue
		}
		if used, _ := s.repoUsed(r); used >= l.Bytes {
			return fmt.Errorf("storage limit of repository %q reached: about %s used of %s. Free space with forget and prune, or raise the limit in Infrastructure > Storage", repoID, humanSize(used), humanSize(l.Bytes))
		}
	}
	return nil
}

// limitStates returns the limit state of every repository with a limit.
func (s *Service) limitStates(cfg *v1.Config) map[string]string {
	out := map[string]string{}
	limits, err := s.loadLimits()
	if err != nil || len(limits) == 0 {
		return out
	}
	for _, r := range cfg.Repos {
		if l, ok := limits[r.Id]; ok {
			used, _ := s.repoUsed(r)
			out[r.Id] = limitState(used, &l)
		}
	}
	return out
}

// checkLimits notifies when a repository gets close to or reaches its limit,
// and when it is below the warning level again.
func (s *Service) checkLimits(cfg *v1.Config) {
	limits, err := s.loadLimits()
	if err != nil {
		return
	}
	for _, r := range cfg.Repos {
		key := "limit:" + r.Id
		l, ok := limits[r.Id]
		state := ""
		var used int64
		if ok {
			used, _ = s.repoUsed(r)
			state = limitState(used, &l)
		}
		s.mu.Lock()
		prev := s.notified[key]
		s.notified[key] = state
		s.mu.Unlock()
		if state == prev || !ok {
			continue
		}
		switch state {
		case LimitReached:
			what := "New backups still run."
			if l.Block {
				what = "New backups are refused until space is freed or the limit is raised."
			}
			s.notify("Relyper Backup: storage limit of repository "+r.Id+" reached",
				fmt.Sprintf("About %s used of %s. %s", humanSize(used), humanSize(l.Bytes), what))
		case LimitWarning:
			if prev != LimitReached {
				s.notify("Relyper Backup: repository "+r.Id+" is close to its storage limit",
					fmt.Sprintf("About %s used of %s (%d%% or more).", humanSize(used), humanSize(l.Bytes), LimitWarnPercent))
			}
		case LimitOK:
			if prev == LimitWarning || prev == LimitReached {
				s.notify("Relyper Backup: repository "+r.Id+" is below its storage limit again", fmt.Sprintf("About %s used of %s.", humanSize(used), humanSize(l.Bytes)))
			}
		}
	}
}
