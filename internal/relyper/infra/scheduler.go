package infra

import (
	"context"
	"time"

	"github.com/garethgeorge/backrest/internal/relyper/quota"

	"go.uber.org/zap"
)

// Run performs periodic verification until ctx ends: for every app plan, a
// file restore test every RELYPER_VERIFY_INTERVAL_DAYS, and for apps with
// databases a database restore test of every new snapshot (see autotest.go).
// It also
// sends a notification when the coverage of an app gets worse than
// "protected". A failure never touches backups.
func (s *Service) Run(ctx context.Context) {
	// Refuse backups into repositories whose storage limit is reached.
	quota.SetGate(s.BackupAllowed)
	defer quota.SetGate(nil)
	go s.watchOperations(ctx)
	go s.migratePlans(ctx)
	go s.cleanupInterrupted(ctx)  // relyper #97
	go s.runStaleLockCleanup(ctx) // relyper #102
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
		s.autoTests(ctx, cfg)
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
