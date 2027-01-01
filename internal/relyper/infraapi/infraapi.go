// Package infraapi is Relyper-owned: the JSON API of the Infrastructure page
// (discovery, coverage, app plans, verification, readiness, recovery
// report). It is mounted behind the web UI authentication at /relyper/infra/.
package infraapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	v1 "github.com/garethgeorge/backrest/gen/go/v1"
	"github.com/garethgeorge/backrest/internal/auth"
	"github.com/garethgeorge/backrest/internal/relyper/discovery"
	"github.com/garethgeorge/backrest/internal/relyper/infra"
)

// Prefix of all routes.
const Prefix = "/relyper/infra/"

// Handler serves the API.
type Handler struct {
	Infra *infra.Service
	// PlanExists reports whether a plan ID is configured.
	PlanExists func(id string) bool
}

func user(r *http.Request) string {
	if u, ok := r.Context().Value(auth.UserContextKey).(*v1.User); ok && u != nil {
		return "user:" + u.GetName()
	}
	return "user:anonymous (authentication disabled)"
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

type body struct {
	App    string `json:"app"`
	Repo   string `json:"repo"`
	PlanID string `json:"plan_id"`
	Plan   string `json:"plan"`
	// Paths chooses the items of an app plan (nil: the defaults).
	Paths []string `json:"paths"`
	// Tags are the Relyper Backup tags of an app (tags/set).
	Tags []string `json:"tags"`
	// Service, Database and Skip for skip/set: mark an app (service empty)
	// or one database of a service as "no backup wanted".
	Service  string `json:"service"`
	Database string `json:"database"`
	Skip     bool   `json:"skip"`
	// Snapshot and Pinned for snapshots/pin.
	Snapshot string `json:"snapshot"`
	Pinned   bool   `json:"pinned"`
	// LimitBytes and Block for limit/set (0 removes the limit).
	LimitBytes int64 `json:"limit_bytes"`
	Block      bool  `json:"block"`
	// Token for locks/remove: the set of locks the user confirmed.
	Token string `json:"token"`
	// Password for repo-key/check (relyper #114). Used once, never stored,
	// logged or returned.
	Password string `json:"password"`
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	route := strings.TrimPrefix(r.URL.Path, Prefix)
	ctx := r.Context()
	var b body
	var raw json.RawMessage
	if r.Method == http.MethodPost {
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		if err := json.NewDecoder(r.Body).Decode(&raw); err != nil || json.Unmarshal(raw, &b) != nil {
			fail(w, http.StatusBadRequest, errors.New("invalid JSON body"))
			return
		}
	} else if r.Method != http.MethodGet {
		fail(w, http.StatusMethodNotAllowed, errors.New("method not allowed"))
		return
	}
	get := r.Method == http.MethodGet
	switch {
	case get && route == "inventory":
		writeJSON(w, http.StatusOK, h.Infra.Inventory(ctx, r.URL.Query().Get("refresh") == "1"))
	case get && route == "coverage":
		if r.URL.Query().Get("refresh") == "1" {
			h.Infra.Inventory(ctx, true)
		}
		rep, err := h.Infra.Coverage(ctx)
		respond(w, rep, err)
	case get && route == "plan-contents":
		c, err := h.Infra.PlanContents(ctx, r.URL.Query().Get("plan"))
		if errors.Is(err, infra.ErrPlanNotFound) {
			fail(w, http.StatusNotFound, err)
			return
		}
		respond(w, c, err)
	case get && route == "usage":
		u, err := h.Infra.Usage(ctx)
		respond(w, u, err)
	case get && route == "overview":
		o, err := h.Infra.Overview(ctx)
		respond(w, o, err)
	case get && route == "readiness":
		rep, err := h.Infra.Readiness(ctx)
		respond(w, rep, err)
	case get && route == "report":
		md, err := h.Infra.RecoveryReport(ctx)
		if err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="relyper-recovery-report-`+time.Now().Format("2006-01-02")+`.md"`)
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte(md))
	case get && route == "results":
		q := r.URL.Query()
		writeJSON(w, http.StatusOK, map[string]any{
			"database_restore_tests": h.Infra.Verifications(q.Get("app")),
			"file_restore_tests":     h.Infra.RestoreTests(q.Get("plan")),
			// relyper #93: the latest (possibly running) test with its steps.
			"live_database_test": h.Infra.LiveTest(infra.TestDatabase, q.Get("app")),
			"live_file_test":     h.Infra.LiveTest(infra.TestFiles, q.Get("plan")),
			// relyper #99: when the next automatic test runs.
			"next_database_test": h.Infra.NextDatabaseTest(ctx, q.Get("app")),
			"next_file_test":     h.Infra.NextFileTest(q.Get("plan")),
		})
	case get && route == "restore-tests":
		o, err := h.Infra.RestoreTestOverview(ctx)
		respond(w, o, err)
	case get && route == "notifications":
		writeJSON(w, http.StatusOK, h.Infra.Notifications())
	case get && route == "settings":
		st := h.Infra.Settings()
		writeJSON(w, http.StatusOK, map[string]any{
			"dump_dir": st.DumpDir, "coverage_max_age_hours": int(st.CoverageMaxAge.Hours()),
			"verify_interval_days": int(st.VerifyInterval.Hours() / 24), "notification_targets": len(st.NotifyURLs),
			"docker_endpoint": st.DockerEndpoint,
		})
	case !get && route == "plan/propose":
		p, err := h.Infra.ProposeAppPlan(ctx, b.App)
		if err == nil {
			h.Infra.MeasurePlanItems(ctx, p) // relyper #104
		}
		respond(w, p, err)
	case !get && route == "plan/create":
		p, err := h.Infra.CreateAppPlan(ctx, infra.CreateAppPlanRequest{AppID: b.App, RepoID: b.Repo, PlanID: b.PlanID, Paths: b.Paths}, user(r))
		respond(w, p, err)
	case !get && route == "skip/set":
		err := h.Infra.SetSkip(b.App, b.Service, b.Database, b.Skip, user(r))
		respond(w, map[string]any{"app": b.App, "service": b.Service, "database": b.Database, "skip": b.Skip}, err)
	case !get && route == "tags/set":
		t, err := h.Infra.SetTags(ctx, b.App, b.Tags, user(r))
		respond(w, map[string]any{"app": b.App, "tags": t}, err)
	case !get && route == "snapshots/pin":
		err := h.Infra.SetPinned(ctx, b.Repo, b.Snapshot, b.Pinned, user(r))
		respond(w, map[string]any{"repo": b.Repo, "snapshot": b.Snapshot, "pinned": b.Pinned}, err)
	case !get && route == "limit/set":
		l, err := h.Infra.SetRepoLimit(b.Repo, b.LimitBytes, b.Block, user(r))
		respond(w, map[string]any{"repo": b.Repo, "limit": l}, err)
	case get && route == "locks":
		// relyper #101: restic locks of a repository with their owner.
		l, err := h.Infra.RepoLocks(ctx, r.URL.Query().Get("repo"))
		respond(w, l, err)
	case !get && route == "locks/remove":
		res, err := h.Infra.RemoveRepoLocks(ctx, b.Repo, b.Token, user(r))
		if errors.Is(err, infra.ErrLocksChanged) {
			fail(w, http.StatusConflict, err)
			return
		}
		respond(w, res, err)
	case get && route == "repo-key":
		// relyper #114: time and result of the latest key check.
		rec, err := h.Infra.RepoKeyCheck(r.URL.Query().Get("repo"))
		respond(w, map[string]any{"repo": r.URL.Query().Get("repo"), "last_check": rec}, err)
	case !get && route == "repo-key/check":
		rec, err := h.Infra.CheckRepoKey(ctx, b.Repo, b.Password, user(r))
		if errors.Is(err, infra.ErrKeyCheckLimit) {
			fail(w, http.StatusTooManyRequests, err)
			return
		}
		respond(w, rec, err)
	case !get && route == "restore/stage":
		res, err := h.Infra.StageAppRestore(ctx, b.App, user(r))
		respond(w, res, err)
	case get && route == "restore/guide":
		g, err := h.Infra.AppRecoveryGuideFor(ctx, r.URL.Query().Get("app"), r.URL.Query().Get("staging"), r.URL.Query()["database"])
		respond(w, g, err)
	case !get && route == "setup/propose":
		var sr infra.SetupRequest
		if err := json.Unmarshal(raw, &sr); err != nil {
			fail(w, http.StatusBadRequest, err)
			return
		}
		p, err := h.Infra.ProposeSetup(ctx, sr)
		respond(w, p, err)
	case !get && route == "setup/create":
		var sr infra.SetupCreateRequest
		if err := json.Unmarshal(raw, &sr); err != nil {
			fail(w, http.StatusBadRequest, err)
			return
		}
		res, err := h.Infra.CreateSetup(ctx, sr, user(r))
		respond(w, res, err)
	case !get && route == "dump":
		m, err := h.Infra.DumpNow(ctx, b.App, user(r))
		respond(w, m, err)
	case !get && route == "verify":
		if !discovery.ValidAppID(b.App) {
			fail(w, http.StatusBadRequest, errors.New("invalid app"))
			return
		}
		if err := h.Infra.StartVerifyApp(b.App, "manual", user(r)); err != nil {
			fail(w, http.StatusConflict, err)
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]string{"message": "started"})
	case !get && route == "restore-test":
		if h.PlanExists != nil && !h.PlanExists(b.Plan) {
			fail(w, http.StatusNotFound, errors.New("plan not found"))
			return
		}
		if err := h.Infra.StartRestoreTest(b.Plan, "manual", user(r)); err != nil {
			fail(w, http.StatusConflict, err)
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]string{"message": "started"})
	case !get && route == "notify-test":
		res, err := h.Infra.SendTestNotification(user(r))
		if errors.Is(err, infra.ErrTooManyNoteTests) {
			fail(w, http.StatusTooManyRequests, err)
			return
		}
		respond(w, map[string]any{"results": res}, err)
	default:
		fail(w, http.StatusNotFound, errors.New("not found"))
	}
}

func respond(w http.ResponseWriter, v any, err error) {
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}
