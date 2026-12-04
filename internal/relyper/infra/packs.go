// Relyper-owned: find pack files that restore tests or checks could not
// read, and repair them with "restic repair packs" (relyper #107). Some
// storage (seen with an FTP server) lists a pack but refuses to return its
// content, every time. restic then cannot restore the files in it, and new
// backups keep pointing to the same unreadable data because it is already in
// the index. Repairing removes those packs from the repository; the next
// backups upload the data again.
package infra

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	v1 "github.com/garethgeorge/backrest/gen/go/v1"
	"github.com/garethgeorge/backrest/internal/oplog"
	"github.com/garethgeorge/backrest/internal/orchestrator/tasks"
)

// DamagedPack is one pack file that could not be read.
type DamagedPack struct {
	ID string `json:"id"`
	// SeenIn says where the read failed (restore test of an app or plan,
	// repository check, or given by the caller), newest first.
	SeenIn   []string `json:"seen_in"`
	LastSeen string   `json:"last_seen,omitempty"`
}

// DamagedPacks is the result of FindDamagedPacks.
type DamagedPacks struct {
	Repo  string        `json:"repo"`
	Packs []DamagedPack `json:"packs"`
	// NotFound are IDs from the failures that are no longer in the
	// repository (removed by a prune or an earlier repair).
	NotFound []string `json:"not_found,omitempty"`
	// Token must be passed to RepairDamagedPacks; it changes when the set of
	// packs changes.
	Token     string `json:"pack_token,omitempty"`
	CanRepair bool   `json:"can_repair"`
	Reason    string `json:"reason,omitempty"`
	// Plans get a new backup right after the repair.
	Plans []string `json:"plans_backed_up_after_repair,omitempty"`
	Note  string   `json:"note"`
	// LastRepair is the latest repair since the server started.
	LastRepair *RepairedPacks `json:"last_repair,omitempty"`
}

// damagedPackWindow: failures older than this are not looked at.
const damagedPackWindow = 14 * 24 * time.Hour

var (
	packRefRe    = regexp.MustCompile(`<data/([0-9a-f]{8,64})>`)
	packRepairRe = regexp.MustCompile(`repair packs((?:\s+[0-9a-f]{64})+)`)
	packWordRe   = regexp.MustCompile(`\bpack ([0-9a-f]{64})\b`)
	hexIDRe      = regexp.MustCompile(`^[0-9a-f]{8,64}$`)
)

// packIDsIn returns the pack IDs or ID prefixes named in restic output.
func packIDsIn(text string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(id string) {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	for _, m := range packRefRe.FindAllStringSubmatch(text, -1) {
		add(m[1])
	}
	for _, m := range packRepairRe.FindAllStringSubmatch(text, -1) {
		for _, id := range strings.Fields(m[1]) {
			add(id)
		}
	}
	for _, m := range packWordRe.FindAllStringSubmatch(text, -1) {
		add(m[1])
	}
	return out
}

func jsonText(v any) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return b.String()
}

type packSighting struct {
	prefix string
	where  string
	at     time.Time
}

// packFailures collects the packs named in failed restore tests and checks
// of the repository within damagedPackWindow.
func (s *Service) packFailures(cfg *v1.Config, repoID string, now time.Time) []packSighting {
	var out []packSighting
	from := now.Add(-damagedPackWindow)
	s.store.mu.Lock()
	for app, recs := range s.store.st.Verifications {
		for _, r := range recs {
			t, _ := time.Parse(time.RFC3339, r.Time)
			if r.Repo != repoID || r.OK || t.Before(from) {
				continue
			}
			for _, id := range packIDsIn(jsonText(r)) {
				out = append(out, packSighting{id, "database restore test of " + app, t})
			}
		}
	}
	for plan, recs := range s.store.st.RestoreTests {
		for _, r := range recs {
			t, _ := time.Parse(time.RFC3339, r.Time)
			if r.Repo != repoID || t.Before(from) {
				continue
			}
			for _, id := range packIDsIn(jsonText(r)) {
				out = append(out, packSighting{id, "file restore test of plan " + plan, t})
			}
		}
	}
	s.store.mu.Unlock()
	for _, live := range s.liveRuns() {
		if live.Running || live.OK {
			continue
		}
		t, _ := time.Parse(time.RFC3339, live.Started)
		for _, id := range packIDsIn(jsonText(live)) {
			out = append(out, packSighting{id, live.Kind + " restore test of " + live.Target, t})
		}
	}
	if s.d.OpLog == nil {
		return out
	}
	var guid string
	for _, r := range cfg.Repos {
		if r.Id == repoID {
			guid = r.Guid
		}
	}
	if guid == "" {
		return out
	}
	q := oplog.Query{}.SetInstanceID(cfg.Instance).SetRepoGUID(guid).SetReversed(true).SetLimit(2000)
	_ = s.d.OpLog.Query(q, func(op *v1.Operation) error {
		t := time.UnixMilli(op.UnixTimeStartMs)
		if t.Before(from) {
			return errStopQuery
		}
		if op.GetOperationCheck() == nil || op.Status != v1.OperationStatus_STATUS_ERROR {
			return nil
		}
		for _, id := range packIDsIn(op.DisplayMessage) {
			out = append(out, packSighting{id, fmt.Sprintf("repository check (operation %d)", op.Id), t})
		}
		return nil
	})
	return out
}

// liveRuns returns copies of the restore tests since the server started.
func (s *Service) liveRuns() []*TestRun {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*TestRun
	for _, r := range s.runs {
		if r != nil {
			out = append(out, r.copy())
		}
	}
	return out
}

func packToken(ids []string) string {
	h := sha256.Sum256([]byte(strings.Join(ids, "\n")))
	return hex.EncodeToString(h[:16])
}

// FindDamagedPacks lists the packs of a repository that restore tests or
// checks could not read in the last 14 days, plus the IDs given in extra
// (full IDs or prefixes of at least 8 hex characters, e.g. from the output
// of a check). It reads the pack list of the repository (no lock).
func (s *Service) FindDamagedPacks(ctx context.Context, repoID string, extra []string) (*DamagedPacks, error) {
	cfg, err := s.cfg()
	if err != nil {
		return nil, err
	}
	var plans []string
	found := false
	for _, r := range cfg.Repos {
		found = found || r.Id == repoID
	}
	if !found {
		return nil, fmt.Errorf("repository %q not found", repoID)
	}
	for _, p := range cfg.Plans {
		if p.Repo == repoID && !p.GetSchedule().GetDisabled() {
			plans = append(plans, p.Id)
		}
	}
	sort.Strings(plans)
	now := time.Now()
	sightings := s.packFailures(cfg, repoID, now)
	for _, id := range extra {
		id = strings.ToLower(strings.TrimSpace(id))
		if !hexIDRe.MatchString(id) {
			return nil, fmt.Errorf("%q is not a pack ID (8 to 64 hex characters)", id)
		}
		sightings = append(sightings, packSighting{id, "given by the caller", now})
	}
	out := &DamagedPacks{Repo: repoID, Packs: []DamagedPack{}, Plans: plans, LastRepair: getRepair(repoID),
		Note: "Repairing copies whatever can still be read out of these packs, removes the packs from the repository and then backs up every plan of the repository again, so that data that could not be read is uploaded again. Old snapshots whose data has changed since may stay incomplete; a check afterwards shows them."}
	if len(sightings) == 0 {
		out.Reason = "No restore test or check of the last 14 days failed to read a pack."
		return out, nil
	}
	if s.d.Orchestrator == nil {
		return nil, errors.New("no orchestrator")
	}
	ro, err := s.d.Orchestrator.GetRepoOrchestrator(repoID)
	if err != nil {
		return nil, err
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	all, err := ro.ListPacks(cctx)
	if err != nil {
		return nil, fmt.Errorf("list the packs of the repository: %w", err)
	}
	sort.Strings(all)
	sort.SliceStable(sightings, func(i, j int) bool { return sightings[i].at.After(sightings[j].at) })
	byID := map[string]*DamagedPack{}
	var ids []string
	missing := map[string]bool{}
	for _, sg := range sightings {
		i := sort.SearchStrings(all, sg.prefix)
		if i >= len(all) || !strings.HasPrefix(all[i], sg.prefix) {
			missing[sg.prefix] = true
			continue
		}
		if i+1 < len(all) && strings.HasPrefix(all[i+1], sg.prefix) {
			continue // ambiguous prefix
		}
		id := all[i]
		p := byID[id]
		if p == nil {
			p = &DamagedPack{ID: id, LastSeen: fmtTime(sg.at)}
			byID[id] = p
			ids = append(ids, id)
		}
		dup := false
		for _, w := range p.SeenIn {
			dup = dup || w == sg.where
		}
		if !dup {
			p.SeenIn = append(p.SeenIn, sg.where)
		}
	}
	sort.Strings(ids)
	for _, id := range ids {
		out.Packs = append(out.Packs, *byID[id])
	}
	for id := range missing {
		out.NotFound = append(out.NotFound, id)
	}
	sort.Strings(out.NotFound)
	if len(ids) == 0 {
		out.Reason = "The packs named in the failures are no longer in the repository."
		return out, nil
	}
	out.Token = packToken(ids)
	if r := getRepair(repoID); r != nil && r.State == "running" {
		out.Reason = "A repair is running."
		return out, nil
	}
	if s.anyTestRunning() {
		out.Reason = "A restore test is running; repair when it has finished."
		return out, nil
	}
	out.CanRepair = true
	return out, nil
}

// RepairedPacks is the result of RepairDamagedPacks.
type RepairedPacks struct {
	Repo     string   `json:"repo"`
	Packs    []string `json:"packs"`
	State    string   `json:"state"` // running, done, failed
	Started  string   `json:"started"`
	Finished string   `json:"finished,omitempty"`
	Output   string   `json:"output,omitempty"`
	// CopiesDir holds restic's copies of the repaired packs; delete it once
	// a check passed.
	CopiesDir string  `json:"copies_dir,omitempty"`
	BackupOps []int64 `json:"backup_operations"`
	Message   string  `json:"message"`
}

// RepairDamagedPacks starts "restic repair packs" in the background for
// the packs that FindDamagedPacks returns (with the same extra IDs), if they
// still match token; when it succeeds, every enabled plan of the repository
// is backed up again.
func (s *Service) RepairDamagedPacks(ctx context.Context, repoID string, extra []string, token, actor string) (*RepairedPacks, error) {
	cur, err := s.FindDamagedPacks(ctx, repoID, extra)
	if err != nil {
		return nil, err
	}
	if token == "" || cur.Token != token {
		s.record(actor, "repair_damaged_packs", "refused", fmt.Sprintf("repo %s: packs changed", repoID))
		return nil, errors.New("the damaged packs changed since they were shown; look at them again")
	}
	if !cur.CanRepair {
		s.record(actor, "repair_damaged_packs", "refused", fmt.Sprintf("repo %s: %s", repoID, cur.Reason))
		return nil, errors.New(cur.Reason)
	}
	var ids []string
	for _, p := range cur.Packs {
		ids = append(ids, p.ID)
	}
	ro, err := s.d.Orchestrator.GetRepoOrchestrator(repoID)
	if err != nil {
		return nil, err
	}
	res := &RepairedPacks{Repo: repoID, Packs: ids, State: "running", Started: fmtTime(time.Now())}
	setRepair(res)
	go s.runRepair(ro, res, cur.Plans, actor)
	out := *res
	out.Message = fmt.Sprintf("Repair of %d pack(s) started. It waits up to 15 minutes for running backups; afterwards every plan of the repository is backed up again. See last_repair in find_damaged_packs.", len(ids))
	return &out, nil
}

var (
	repairMu   sync.Mutex
	lastRepair = map[string]*RepairedPacks{}
)

func setRepair(r *RepairedPacks) {
	repairMu.Lock()
	defer repairMu.Unlock()
	c := *r
	lastRepair[r.Repo] = &c
}

func getRepair(repo string) *RepairedPacks {
	repairMu.Lock()
	defer repairMu.Unlock()
	if r := lastRepair[repo]; r != nil {
		c := *r
		return &c
	}
	return nil
}

func (s *Service) runRepair(ro interface {
	RepairPacks(ctx context.Context, ids []string, dir string, output io.Writer) error
}, res *RepairedPacks, plans []string, actor string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Hour)
	defer cancel()
	var buf bytes.Buffer
	// restic saves a copy of every pack it repairs into its working
	// directory; keep them with the data, not in the container.
	dir := filepath.Join(s.d.DataDir, "pack-copies", time.Now().UTC().Format("20060102-150405"))
	err := os.MkdirAll(dir, 0o700)
	if err == nil {
		res.CopiesDir = dir
		err = ro.RepairPacks(ctx, res.Packs, dir, &buf)
	}
	res.Output = tail(buf.String(), 4000)
	res.Finished = fmtTime(time.Now())
	if err != nil {
		res.State = "failed"
		res.Message = err.Error()
		setRepair(res)
		s.record(actor, "repair_damaged_packs", "failed", fmt.Sprintf("repo %s: %v", res.Repo, err))
		return
	}
	s.record(actor, "repair_damaged_packs", "ok", fmt.Sprintf("repo %s: repaired %d pack(s): %s", res.Repo, len(res.Packs), strings.Join(res.Packs, " ")))
	if repo, err := s.d.Orchestrator.GetRepo(res.Repo); err == nil {
		for _, planID := range plans {
			plan, err := s.d.Orchestrator.GetPlan(planID)
			if err != nil {
				continue
			}
			if id, err := s.d.Orchestrator.ScheduleTask(tasks.NewOneoffBackupTask(repo, plan, time.Now(), false), tasks.TaskPriorityInteractive); err == nil {
				res.BackupOps = append(res.BackupOps, id)
			}
		}
	}
	res.State = "done"
	res.Message = fmt.Sprintf("Repaired %d pack(s) and queued %d backup(s) to upload the missing data again. Run the restore tests and a check when the backups are done.", len(res.Packs), len(res.BackupOps))
	setRepair(res)
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "…" + s[len(s)-n:]
}
