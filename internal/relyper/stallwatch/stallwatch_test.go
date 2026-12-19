package stallwatch

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestFiresWithoutProgress(t *testing.T) {
	ctx, w := start(context.Background(), 50*time.Millisecond, 10*time.Millisecond)
	defer w.Stop()
	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("watch did not fire")
	}
	if !w.Fired() || !errors.Is(context.Cause(ctx), ErrStalled) {
		t.Fatalf("fired=%v cause=%v", w.Fired(), context.Cause(ctx))
	}
	if err := w.Explain(context.Canceled, 3); err == nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("explain: %v", err)
	}
}

func TestProgressKeepsAlive(t *testing.T) {
	ctx, w := start(context.Background(), 80*time.Millisecond, 10*time.Millisecond)
	defer w.Stop()
	for i := int64(1); i <= 20; i++ {
		w.Report(Progress{BytesDone: i})
		time.Sleep(15 * time.Millisecond)
	}
	if ctx.Err() != nil || w.Fired() {
		t.Fatal("watch fired despite progress")
	}
}

func TestSameStatusIsNoProgress(t *testing.T) {
	ctx, w := start(context.Background(), 60*time.Millisecond, 10*time.Millisecond)
	defer w.Stop()
	deadline := time.After(2 * time.Second)
	for ctx.Err() == nil {
		w.Report(Progress{BytesDone: 5, TotalBytes: 10})
		select {
		case <-deadline:
			t.Fatal("repeated identical status kept the backup alive")
		case <-time.After(5 * time.Millisecond):
		}
	}
	if !w.Fired() {
		t.Fatal("not marked as fired")
	}
}

func TestOffAndStop(t *testing.T) {
	ctx, w := start(context.Background(), 0, 10*time.Millisecond)
	time.Sleep(30 * time.Millisecond)
	if ctx.Err() != nil {
		t.Fatal("watch with limit 0 cancelled")
	}
	w.Stop()
	if ctx.Err() == nil || w.Fired() {
		t.Fatal("stop must release the context without firing")
	}
	if err := errors.New("x"); w.Explain(err, 1) != err {
		t.Fatal("explain changed an error of a watch that did not fire")
	}
}

func TestLimitEnv(t *testing.T) {
	t.Setenv(EnvVar, "")
	if Limit() != DefaultLimit {
		t.Fatal("default")
	}
	t.Setenv(EnvVar, "0")
	if Limit() != 0 {
		t.Fatal("off")
	}
	t.Setenv(EnvVar, "45")
	if Limit() != 45*time.Minute {
		t.Fatal("45")
	}
	t.Setenv(EnvVar, "x")
	if Limit() != DefaultLimit {
		t.Fatal("invalid")
	}
}
