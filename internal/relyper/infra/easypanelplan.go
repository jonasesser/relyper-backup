// Relyper-owned: moving the plan of Easypanel itself from a fixed path list
// to the list its hook makes before every backup.
package infra

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	v1 "github.com/garethgeorge/backrest/gen/go/v1"
	"github.com/garethgeorge/backrest/internal/relyper/discovery"
	"go.uber.org/zap"
)

// hasPathsHook reports whether the plan lists its Easypanel files itself.
func hasPathsHook(p *v1.Plan) bool {
	for _, h := range p.GetHooks() {
		if easypanelPathsRe.MatchString(h.GetActionCommand().GetCommand()) {
			return true
		}
	}
	return false
}

// migrateEasypanelPlan changes a plan of Easypanel itself that was created
// with a fixed path list, so it finds new services before every backup.
// What it took stays: settings entries left out stay left out, extra
// entries and paths outside Easypanel stay in; the service files are listed
// again before every backup. Service files left out before cannot be told
// apart from files of new services, so they are taken again.
func (s *Service) migrateEasypanelPlan(ctx context.Context) error {
	cfg, err := s.cfg()
	if err != nil {
		return err
	}
	id := DefaultPlanID(discovery.EasypanelSystemID)
	old := s.plan(cfg, id)
	if old == nil || hasPathsHook(old) {
		return nil
	}
	inv := s.Inventory(ctx, false)
	if !inv.Docker.Available || !inv.Docker.Easypanel {
		return nil // try again on the next round
	}
	prop, err := s.ProposeAppPlan(ctx, discovery.EasypanelSystemID)
	if err != nil || prop.PathsHook == "" {
		return err
	}
	if !planCovers(old, filepath.Join(rootOf(prop.PathsHook), "data")) {
		return nil // not the plan this app plan created
	}
	items := map[string]bool{}
	var selected []string
	for _, it := range prop.Items {
		items[it.Path] = true
		switch {
		case it.Required:
		case it.Auto && it.Kind == "config": // service files: as found now
			selected = append(selected, it.Path)
		case planCovers(old, it.Path):
			selected = append(selected, it.Path)
		}
	}
	if err := prop.choose(selected); err != nil {
		return err
	}
	projects := filepath.Join(rootOf(prop.PathsHook), "projects") + "/"
	paths := slices.Clone(prop.Paths)
	for _, p := range old.Paths {
		// Files inside a service folder were items of the old list; the
		// hook lists them now. Broader paths and others stay as chosen.
		if items[p] || slices.Contains(paths, p) || (strings.HasPrefix(p, projects) && strings.Count(strings.TrimPrefix(p, projects), "/") >= 2) {
			continue
		}
		paths = append(paths, p)
	}
	excludes := slices.Clone(prop.Excludes)
	for _, e := range old.Excludes {
		if !slices.Contains(excludes, e) {
			excludes = append(excludes, e)
		}
	}
	if err := os.MkdirAll(filepath.Dir(prop.PathsFile), 0o700); err != nil {
		return fmt.Errorf("creating the dump directory: %w", err)
	}
	err = s.d.Config.Transform(func(cfg *v1.Config) (*v1.Config, error) {
		p := s.plan(cfg, id)
		if p == nil || hasPathsHook(p) {
			return cfg, nil
		}
		p.Paths, p.Excludes = paths, excludes
		p.Hooks = append(p.Hooks, startHook(prop.PathsHook))
		p.BackupFlags = append([]string{filesFromFlag + prop.PathsFile}, p.BackupFlags...)
		cfg.Modno++
		return cfg, nil
	})
	if err != nil {
		s.record("system", "app_plan.update", "error", id+": "+err.Error())
		return err
	}
	s.record("system", "app_plan.update", "ok", id+": lists the Easypanel files before every backup, so new services are backed up")
	return nil
}

// rootOf returns the Easypanel directory of a paths hook.
func rootOf(hook string) string {
	if m := easypanelPathsRe.FindStringSubmatch(hook); m != nil {
		return m[1]
	}
	return ""
}

func (s *Service) migratePlans(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			zap.S().Errorw("relyper plan update failed", "panic", r)
		}
	}()
	if err := s.migrateEasypanelPlan(ctx); err != nil {
		zap.S().Warnw("updating the plan of Easypanel", "error", err)
	}
}
