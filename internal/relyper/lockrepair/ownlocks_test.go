package lockrepair

import (
	"testing"

	v1 "github.com/garethgeorge/backrest/gen/go/v1"
)

func TestRecordHost(t *testing.T) {
	dir := t.TempDir()
	if p := recordHost(dir, "a"); len(p) != 0 {
		t.Fatalf("first start: %v", p)
	}
	recordHost(dir, "b")
	p := recordHost(dir, "c")
	if !p["a"] || !p["b"] || p["c"] || len(p) != 2 {
		t.Fatalf("previous: %v", p)
	}
	if p := PreviousHosts(dir, "c"); !p["a"] || !p["b"] || p["c"] {
		t.Fatalf("PreviousHosts: %v", p)
	}
	// A restart of the same container keeps the list.
	if p := recordHost(dir, "c"); len(p) != 2 {
		t.Fatalf("restart: %v", p)
	}
}

func TestRestartIncompleteForgetIsRepaired(t *testing.T) {
	op := &v1.Operation{Status: v1.OperationStatus_STATUS_ERROR, DisplayMessage: "Operation was incomplete when orchestrator was restarted.",
		Op: &v1.Operation_OperationForget{OperationForget: &v1.OperationForget{}}}
	if !IsLockFailure(op) {
		t.Fatal("a forget cut off by a restart must be retried")
	}
	op.Op = &v1.Operation_OperationCheck{OperationCheck: &v1.OperationCheck{}}
	if IsLockFailure(op) {
		t.Fatal("only forgets")
	}
}
