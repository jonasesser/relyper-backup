// Relyper-owned: apps, databases and single volumes the user does not want
// backed up.
//
// Some apps hold nothing worth keeping (a Redis cache, a test app, the
// operation history of a tool). Marking them keeps the coverage honest:
// they are shown as "no backup wanted" instead of "unprotected" and do not
// count as open. The marks are stored next to the configuration
// (relyper-skips.json), so a backup of /config keeps them.
package infra

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/garethgeorge/backrest/internal/relyper/discovery"
)

// SkipsFileName is the file in the config directory that holds the marks.
const SkipsFileName = "relyper-skips.json"

// Skip is one mark.
type Skip struct {
	By string `json:"by"`
	At string `json:"at"`
}

// skips maps an app ID, or "<app ID>|<service>|<item>" for one item of a
// service, to its mark. The item is named as the coverage names it: for a
// database the engine (whole server) or "<engine> <name>"; for a volume its
// name, for a bind mount its host path.
type skips map[string]Skip

type skipsFile struct {
	Version int   `json:"version"`
	Skips   skips `json:"skips"`
}

func skipKey(appID, service, database string) string {
	if service == "" {
		return appID
	}
	return appID + "|" + service + "|" + database
}

func (s *Service) skipsPath() string {
	if s.s.TagsPath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(s.s.TagsPath), SkipsFileName)
}

// loadSkips reads the marks; a missing file means none.
func (s *Service) loadSkips() (skips, error) {
	path := s.skipsPath()
	if path == "" {
		return skips{}, nil
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return skips{}, nil
	}
	if err != nil {
		return nil, err
	}
	var f skipsFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if f.Skips == nil {
		f.Skips = skips{}
	}
	return f.Skips, nil
}

// SetSkip marks an app (service "") or one item (database, volume, bind
// mount) of one of its services as not to be backed up, or removes the mark.
func (s *Service) SetSkip(appID, service, database string, skip bool, actor string) error {
	if !discovery.ValidAppID(appID) || strings.HasPrefix(appID, discovery.KindGroup+":") ||
		strings.ContainsAny(service+database, "|\n") || len(service) > 255 || len(database) > 1100 || (service == "") != (database == "") {
		return fmt.Errorf("invalid app %q, service %q or database %q", appID, service, database)
	}
	path := s.skipsPath()
	if path == "" {
		return errors.New("no place to store the marks")
	}
	s.mu.Lock()
	all, err := s.loadSkips()
	if err == nil {
		if skip {
			all[skipKey(appID, service, database)] = Skip{By: actor, At: fmtTime(time.Now())}
		} else {
			delete(all, skipKey(appID, service, database))
		}
		var b []byte
		if b, err = json.MarshalIndent(skipsFile{Version: 1, Skips: all}, "", "  "); err == nil {
			tmp := path + ".tmp"
			if err = os.WriteFile(tmp, b, 0o600); err == nil {
				err = os.Rename(tmp, path)
			}
		}
	}
	s.mu.Unlock()
	what := skipKey(appID, service, database)
	if err != nil {
		s.record(actor, "skip.set", "error", what+": "+err.Error())
		return err
	}
	s.record(actor, "skip.set", "ok", fmt.Sprintf("%s: no backup wanted = %v", what, skip))
	return nil
}
