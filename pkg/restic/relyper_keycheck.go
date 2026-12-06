// Relyper-owned: test whether a password opens a repository, without
// storing, logging or passing it on the command line (relyper #114).
package restic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"slices"
)

// ErrWrongPassword: the password opens no key of the repository (restic
// exit code 12).
var ErrWrongPassword = errors.New("the password opens no key of this repository")

// KeyInfo is one key of a repository as "restic key list --json" shows it.
type KeyInfo struct {
	Current  bool   `json:"current"`
	ID       string `json:"id"`
	UserName string `json:"userName"`
	HostName string `json:"hostName"`
	Created  string `json:"created"`
}

// withPassword returns a copy of the repository that uses password. The
// password goes into the environment of the restic process, last, so it
// wins over RESTIC_PASSWORD, RESTIC_PASSWORD_FILE and
// RESTIC_PASSWORD_COMMAND from the configuration or the system
// environment (os/exec uses the last value of a duplicate key).
func (r *Repo) withPassword(password string) *Repo {
	opts := slices.Clone(r.opts)
	opts = append(opts, WithEnv(
		"RESTIC_PASSWORD="+password,
		"RESTIC_PASSWORD_FILE=",
		"RESTIC_PASSWORD_COMMAND=",
	))
	return &Repo{cmd: r.cmd, uri: r.uri, opts: opts}
}

// CheckPassword runs "restic key list --json --no-lock" with password
// instead of the configured one. It writes nothing to the repository (not
// even a lock). It returns the keys of the repository; the one the
// password opened has Current set. A wrong password gives
// ErrWrongPassword, a missing repository ErrRepoNotFound.
func (r *Repo) CheckPassword(ctx context.Context, password string, opts ...GenericOption) ([]KeyInfo, error) {
	if password == "" {
		return nil, errors.New("no password given")
	}
	rp := r.withPassword(password)
	errorCollector := errorMessageCollector{}
	out := bytes.NewBuffer(nil)
	cmd := rp.commandWithContext(ctx, []string{"key", "list", "--json", "--no-lock"}, opts...)
	rp.handleOutput(cmd, withAllTo(&errorCollector), withStdOutTo(out))
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			switch exitErr.ExitCode() {
			case 12:
				return nil, ErrWrongPassword
			case 10:
				return nil, ErrRepoNotFound
			}
		}
		return nil, errorCollector.AddCmdOutputToError(cmd, err)
	}
	return parseKeyList(out.Bytes())
}

// parseKeyList reads the JSON array of "restic key list --json", skipping
// notice lines restic may print before it.
func parseKeyList(b []byte) ([]KeyInfo, error) {
	for _, line := range bytes.Split(b, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 || line[0] != '[' {
			continue
		}
		var keys []KeyInfo
		if err := json.Unmarshal(line, &keys); err == nil {
			return keys, nil
		}
	}
	return nil, errors.New("unexpected output of restic key list")
}
