// Relyper-owned: restore through a local copy that holds the needed pack
// files as whole files, for FTP repositories (relyper #117). See
// relyper_wholepacks.go for why.
package repo

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"sync"

	v1 "github.com/garethgeorge/backrest/gen/go/v1"
	"github.com/garethgeorge/backrest/internal/protoutil"
	"github.com/garethgeorge/backrest/pkg/restic"
	"go.uber.org/zap"
)

// tailBuffer keeps the last max bytes written to it.
type tailBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf.Write(p)
	if over := t.buf.Len() - t.max; over > 0 {
		t.buf.Next(over)
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.buf.String()
}

// restoreWholePacks runs restic restore against a local copy of the
// repository in a hidden folder inside target; the packs restic needs are
// downloaded as whole files. The folder is removed afterwards.
func (r *RepoOrchestrator) restoreWholePacks(ctx context.Context, snapshotID, target string, opts []restic.GenericOption, progressCallback func(*v1.RestoreProgressEntry)) (*v1.RestoreProgressEntry, error) {
	f, err := r.packFetcher()
	if err != nil {
		return nil, err
	}
	return r.restoreWithFetcher(ctx, f, snapshotID, target, opts, progressCallback)
}

func (r *RepoOrchestrator) restoreWithFetcher(ctx context.Context, f packFetcher, snapshotID, target string, opts []restic.GenericOption, progressCallback func(*v1.RestoreProgressEntry)) (*v1.RestoreProgressEntry, error) {
	if err := os.MkdirAll(target, 0o755); err != nil {
		return nil, err
	}
	work, err := os.MkdirTemp(target, ".relyper-whole-packs-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(work)
	log := r.logger(ctx)
	log.Info("restoring through whole pack files (FTP repository)", zap.String("work_dir", work))
	var summary *restic.RestoreProgressEntry
	err = wholePacks(ctx, f, work, func(msg string) { log.Info(msg) }, func(ctx context.Context, uri string) (string, error) {
		out := &tailBuffer{max: 4 << 20}
		var w io.Writer = out
		if l := restic.LoggerFromContext(ctx); l != nil {
			w = io.MultiWriter(out, l)
		}
		s, err := r.repo.WithURI(uri).Restore(restic.ContextWithLogger(ctx, w), snapshotID, func(event *restic.RestoreProgressEntry) {
			if progressCallback != nil {
				progressCallback(protoutil.RestoreProgressEntryToProto(event))
			}
		}, opts...)
		if err != nil {
			return out.String() + "\n" + err.Error(), err
		}
		summary = s
		return "", nil
	})
	if err != nil {
		return nil, fmt.Errorf("restore snapshot %q for repo %v through whole pack files: %w", snapshotID, r.repoConfig.Id, err)
	}
	return protoutil.RestoreProgressEntryToProto(summary), nil
}
