// Relyper-owned: check that a repository password (the operator's main
// key, e.g. from a password manager) opens the repository (relyper #114).
// The password is used for one read-only restic run and is never stored,
// logged or returned; only the time and result of the latest check are
// kept.
package infra

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"time"

	"github.com/garethgeorge/backrest/pkg/restic"
)

// Limits of the key check: a password oracle must not allow guessing.
const (
	keyCheckWindow      = time.Hour
	keyCheckMaxAttempts = 10
	keyCheckMaxLen      = 4096
	keyCheckTimeout     = 5 * time.Minute
)

// ErrKeyCheckLimit: too many key checks for the repository recently.
var ErrKeyCheckLimit = errors.New("too many key checks for this repository in the last hour; try again later")

// KeyCheckRecord is the result of a key check, without the password.
type KeyCheckRecord struct {
	Repo string `json:"repo"`
	At   string `json:"at"`
	By   string `json:"by,omitempty"`
	// OK: the password opens a key of the repository.
	OK bool `json:"ok"`
	// SameAsServer: the password is the one Relyper Backup uses for this
	// repository. Nil when the configuration holds no password (e.g. it
	// comes from RESTIC_PASSWORD_FILE) or the check failed.
	SameAsServer *bool `json:"same_as_server,omitempty"`
	// The key the password opened (restic key list).
	KeyID      string `json:"key_id,omitempty"`
	KeyUser    string `json:"key_user,omitempty"`
	KeyHost    string `json:"key_host,omitempty"`
	KeyCreated string `json:"key_created,omitempty"`
	// Keys is the number of keys in the repository.
	Keys    int    `json:"keys,omitempty"`
	Message string `json:"message"`
}

// RepoKeyCheck is the latest check of a repository, if any.
func (s *Service) RepoKeyCheck(repoID string) (*KeyCheckRecord, error) {
	if _, err := s.repoConfigPassword(repoID); err != nil {
		return nil, err
	}
	if r, ok := s.store.keyCheck(repoID); ok {
		return &r, nil
	}
	return nil, nil
}

// repoConfigPassword returns the password configured for the repository
// ("" if none) and an error if the repository does not exist.
func (s *Service) repoConfigPassword(repoID string) (string, error) {
	cfg, err := s.cfg()
	if err != nil {
		return "", err
	}
	for _, r := range cfg.Repos {
		if r.Id == repoID {
			return r.GetPassword(), nil
		}
	}
	return "", fmt.Errorf("repository %q not found", repoID)
}

// takeKeyAttempt counts one attempt; it returns false when the limit is
// reached.
func (s *Service) takeKeyAttempt(repoID string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.keyAttempts == nil {
		s.keyAttempts = map[string][]time.Time{}
	}
	var recent []time.Time
	for _, t := range s.keyAttempts[repoID] {
		if now.Sub(t) < keyCheckWindow {
			recent = append(recent, t)
		}
	}
	if len(recent) >= keyCheckMaxAttempts {
		s.keyAttempts[repoID] = recent
		return false
	}
	s.keyAttempts[repoID] = append(recent, now)
	return true
}

func (s *Service) runKeyCheck(ctx context.Context, repoID, password string) ([]restic.KeyInfo, error) {
	if s.keyCheck != nil {
		return s.keyCheck(ctx, repoID, password)
	}
	if s.d.Orchestrator == nil {
		return nil, errors.New("no orchestrator")
	}
	ro, err := s.d.Orchestrator.GetRepoOrchestrator(repoID)
	if err != nil {
		return nil, err
	}
	return ro.CheckPassword(ctx, password)
}

// CheckRepoKey tests whether password opens the repository. A wrong
// password is a result (OK false), not an error; errors are for problems
// such as an unreachable storage, after which nothing is recorded.
func (s *Service) CheckRepoKey(ctx context.Context, repoID, password, actor string) (*KeyCheckRecord, error) {
	configured, err := s.repoConfigPassword(repoID)
	if err != nil {
		return nil, err
	}
	if password == "" {
		return nil, errors.New("enter the password to check")
	}
	if len(password) > keyCheckMaxLen {
		return nil, errors.New("the password is too long")
	}
	busyKey := "keycheck:" + repoID
	if !s.lock(busyKey) {
		return nil, errors.New("a key check for this repository is already running")
	}
	defer s.unlock(busyKey)
	if !s.takeKeyAttempt(repoID, time.Now()) {
		s.record(actor, "check_repository_key", "refused", fmt.Sprintf("repo %s: attempt limit reached", repoID))
		return nil, ErrKeyCheckLimit
	}

	cctx, cancel := context.WithTimeout(ctx, keyCheckTimeout)
	defer cancel()
	keys, err := s.runKeyCheck(cctx, repoID, password)
	rec := KeyCheckRecord{Repo: repoID, At: fmtTime(time.Now()), By: actor}
	switch {
	case errors.Is(err, restic.ErrWrongPassword):
		rec.Message = "This password does not open the repository. With it, the backups cannot be restored."
	case errors.Is(err, restic.ErrRepoNotFound):
		s.record(actor, "check_repository_key", "failed", fmt.Sprintf("repo %s: repository not found", repoID))
		return nil, errors.New("the repository was not found at its storage location")
	case err != nil:
		s.record(actor, "check_repository_key", "failed", fmt.Sprintf("repo %s: %s", repoID, firstLine(err.Error())))
		return nil, fmt.Errorf("could not reach the repository: %w", err)
	default:
		rec.OK = true
		rec.Keys = len(keys)
		for _, k := range keys {
			if k.Current {
				rec.KeyID, rec.KeyUser, rec.KeyHost, rec.KeyCreated = shortKeyID(k.ID), k.UserName, k.HostName, keyCreated(k.Created)
			}
		}
	}
	if rec.OK && configured != "" {
		same := subtle.ConstantTimeCompare([]byte(password), []byte(configured)) == 1
		rec.SameAsServer = &same
	}
	if rec.OK {
		switch {
		case rec.SameAsServer == nil:
			rec.Message = "This password opens the repository."
		case *rec.SameAsServer:
			rec.Message = "This password opens the repository. It is the same key Relyper Backup uses for its backups."
		default:
			rec.Message = "This password opens the repository, but it is a different key than the one Relyper Backup uses (for example a recovery kit or a key added by hand)."
		}
	}
	if err := s.store.setKeyCheck(rec); err != nil {
		return nil, fmt.Errorf("save the result: %w", err)
	}
	outcome := "wrong_password"
	if rec.OK {
		outcome = "ok"
	}
	s.record(actor, "check_repository_key", outcome, fmt.Sprintf("repo %s: key %s", repoID, orDash(rec.KeyID)))
	return &rec, nil
}

// keyCreated turns restic's "2006-01-02 15:04:05" (local time of the
// server) into RFC 3339, which every browser parses.
func keyCreated(s string) string {
	if t, err := time.ParseInLocation("2006-01-02 15:04:05", s, time.Local); err == nil {
		return fmtTime(t)
	}
	return s
}

func shortKeyID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
