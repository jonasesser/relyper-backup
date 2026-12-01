package infra

import (
	"context"
	"strings"
	"time"

	"github.com/garethgeorge/backrest/internal/relyper/dbdump"
	"github.com/garethgeorge/backrest/internal/relyper/discovery"
	"github.com/garethgeorge/backrest/internal/relyper/quota"

	"go.uber.org/zap"
)

// Run performs periodic verification until ctx ends: for every app plan, a
// file restore test and (for apps with databases) a database restore test
// whenever the last one is older than RELYPER_VERIFY_INTERVAL_DAYS. It also
// sends a notification when the coverage of an app gets worse than
// "protected". A failure never touches backups.
func (s *Service) Run(ctx context.Context) {
	// Refuse backups into repositories whose storage limit is reached.
	quota.SetGate(s.BackupAllowed)
	defer quota.SetGate(nil)
	go s.watchOperations(ctx)
	go s.migratePlans(ctx)
	go s.cleanupInterrupted(ctx) // relyper #97
	// Give the server time to start before the first round.
	select {
	case <-ctx.Done():
		return
	case <-time.After(5 * time.Minute):
	}
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		s.tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *Service) tick(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			zap.S().Errorw("relyper verification round failed", "panic", r)
		}
	}()
	cfg, err := s.cfg()
	if err != nil {
		return
	}
	now := time.Now()
	s.migratePlans(ctx)
	if err := s.WriteInventory(ctx); err != nil {
		zap.S().Warnw("writing the recovery inventory", "error", err)
	}
	s.checkStorage(ctx, cfg, now)
	s.checkLimits(cfg)
	if len(s.s.NotifyURLs) > 0 {
		s.checkOverduePlans(cfg, now)
	}
	if s.s.VerifyInterval > 0 {
		verified := map[string]bool{}
		for _, p := range cfg.Plans {
			if p.GetSchedule().GetDisabled() || s.planRun(cfg, p.Id).snapshot == nil {
				continue
			}
			appID, _ := HookApp(p)
			if appID == "" && !s.coversDiscoveredApp(ctx, p.Id) {
				continue
			}
			if t := s.store.restoreTests(p.Id); len(t) == 0 || olderThan(t[0].Time, now, s.s.VerifyInterval) {
				if _, err := s.RestoreTest(ctx, p.Id, "schedule", "system"); err != nil {
					zap.S().Warnw("scheduled restore test", "plan", p.Id, "error", err)
				}
			}
			if appID != "" && !strings.HasPrefix(appID, dbdump.SetKeyPrefix) && s.docker != nil {
				verified[appID] = true
				if v := s.store.verifications(appID); len(v) == 0 || olderThan(v[0].Time, now, s.s.VerifyInterval) {
					if _, err := s.VerifyApp(ctx, appID, "schedule", "system"); err != nil {
						zap.S().Warnw("scheduled database verification", "app", appID, "error", err)
					}
				}
			}
		}
		// relyper #94: apps whose databases only a database plan dumps.
		if s.docker != nil && len(dbSetPlans(cfg)) > 0 {
			for _, a := range s.Inventory(ctx, false).Apps {
				if verified[a.ID] || a.Kind == discovery.KindGroup {
					continue
				}
				if v := s.store.verifications(a.ID); len(v) > 0 && !olderThan(v[0].Time, now, s.s.VerifyInterval) {
					continue
				}
				if src, _ := s.verifySources(ctx, cfg, a.ID); len(src) == 0 {
					continue
				}
				if _, err := s.VerifyApp(ctx, a.ID, "schedule", "system"); err != nil {
					zap.S().Warnw("scheduled database verification", "app", a.ID, "error", err)
				}
			}
		}
	}
	if len(s.s.NotifyURLs) > 0 {
		if cov, err := s.Coverage(ctx); err == nil {
			for _, a := range cov.Apps {
				if len(a.Plans) == 0 {
					continue
				}
				if subject, body := s.coverageChange(a.App, a.Name, a.State); subject != "" {
					s.notify(subject, body)
				}
			}
		}
	}
}

func (s *Service) coversDiscoveredApp(ctx context.Context, planID string) bool {
	cov, err := s.Coverage(ctx)
	if err != nil {
		return false
	}
	for _, a := range cov.Apps {
		for _, p := range a.Plans {
			if p == planID {
				return true
			}
		}
	}
	return false
}
