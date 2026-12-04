package mcp

import (
	"strings"
	"testing"
	"time"

	v1 "github.com/garethgeorge/backrest/gen/go/v1"
	"github.com/garethgeorge/backrest/internal/logstore"
)

// relyper #109: the log of a running operation must not block the call.
func TestLogTailOfRunningOperation(t *testing.T) {
	ls, err := logstore.NewLogStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer ls.Close()
	w, err := ls.Create("live", 1, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	w.Write([]byte("reading packs 10%\n"))
	s := &Server{d: Deps{LogStore: ls}}
	start := time.Now()
	out := s.logTail(&v1.Operation{Logref: "live"})
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("took %v", d)
	}
	if !strings.Contains(out, "reading packs 10%") {
		t.Fatalf("tail %q", out)
	}
}
