// Package stallwatch is Relyper-owned (not part of upstream Backrest): it
// stops a restic backup that makes no progress any more.
//
// restic has no overall timeout. When the storage stops answering in the
// middle of an upload (seen with rclone on FTP), the backup waits forever.
// Backrest runs one operation at a time, so every later scheduled backup
// waits behind it. The watch cancels the backup's context when restic has
// reported no progress for the stall limit; restic then gets SIGINT, the
// backup task starts it again, up to Attempts times in all; after that the
// operation fails with a clear message and the queue moves on.
//
// The limit is RELYPER_BACKUP_STALL_MINUTES (default 5, 0 turns the watch
// off). restic reports progress every second while it reads or uploads,
// so minutes without any change mean it hangs.
package stallwatch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// EnvVar names the environment variable with the stall limit in minutes.
const EnvVar = "RELYPER_BACKUP_STALL_MINUTES"

// DefaultLimit is used when EnvVar is not set or invalid.
const DefaultLimit = 5 * time.Minute

// Attempts is how often a stalled backup is run in all before it fails.
const Attempts = 3

// ErrStalled is the cause of the context cancellation when the watch fires.
var ErrStalled = errors.New("backup made no progress")

// Limit returns the configured stall limit; 0 means the watch is off.
func Limit() time.Duration {
	v := strings.TrimSpace(os.Getenv(EnvVar))
	if v == "" {
		return DefaultLimit
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return DefaultLimit
	}
	return time.Duration(n) * time.Minute
}

// Progress is what the watch compares between two restic status messages.
// Other counts non-status messages (errors, verbose status, summary). Sent
// is what the storage has received (internal/relyper/livetransfer, -1 when
// unknown): while an upload to a slow storage is still moving, restic's own
// counters can stand still for many minutes, and that is not a stall.
type Progress struct {
	FilesDone, BytesDone, TotalFiles, TotalBytes int64
	Other                                        int64
	Sent                                         int64
}

// Watch tracks the progress of one backup.
type Watch struct {
	limit  time.Duration
	cancel context.CancelCauseFunc

	mu       sync.Mutex
	last     Progress
	lastMove time.Time
	fired    bool
	stop     chan struct{}
	once     sync.Once
}

// Start returns a context derived from ctx that is cancelled when no
// progress is reported for limit, and the watch. Call Stop when the backup
// has ended. With limit <= 0 the context is only cancelled with ctx.
func Start(ctx context.Context, limit time.Duration) (context.Context, *Watch) {
	return start(ctx, limit, time.Minute)
}

func start(ctx context.Context, limit, tick time.Duration) (context.Context, *Watch) {
	cctx, cancel := context.WithCancelCause(ctx)
	w := &Watch{limit: limit, cancel: cancel, lastMove: time.Now(), stop: make(chan struct{})}
	if limit <= 0 {
		return cctx, w
	}
	if tick > limit {
		tick = limit
	}
	go func() {
		t := time.NewTicker(tick)
		defer t.Stop()
		for {
			select {
			case <-cctx.Done():
				return
			case <-w.stop:
				return
			case <-t.C:
				w.mu.Lock()
				idle := time.Since(w.lastMove)
				if idle >= w.limit {
					w.fired = true
					w.mu.Unlock()
					cancel(fmt.Errorf("%w for %s", ErrStalled, w.limit))
					return
				}
				w.mu.Unlock()
			}
		}
	}()
	return cctx, w
}

// Report records a status message; any change counts as progress.
func (w *Watch) Report(p Progress) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if p != w.last {
		w.last = p
		w.lastMove = time.Now()
	}
}

// Stop ends the watch and releases the derived context.
func (w *Watch) Stop() {
	w.once.Do(func() {
		close(w.stop)
		w.cancel(nil)
	})
}

// Fired reports whether the watch cancelled the backup.
func (w *Watch) Fired() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.fired
}

// Explain wraps err from a backup the watch cancelled with a message that
// says what happened; other errors are returned unchanged.
func (w *Watch) Explain(err error, attempts int) error {
	if err == nil || !w.Fired() {
		return err
	}
	return fmt.Errorf("backup stopped: restic reported no progress for %s in each of %d attempts, the storage probably stopped answering (limit %s=%d minutes): %w",
		w.limit, attempts, EnvVar, int(w.limit/time.Minute), err)
}

// RetriedMessage is the note on a backup that succeeded after a stall.
func RetriedMessage(attempt int) string {
	return fmt.Sprintf("Upload hung and was restarted; attempt %d of %d succeeded.", attempt, Attempts)
}
