package infra

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// relyper #104: proposals show how much data each path holds.
func TestMeasurePlanItems(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a"), make([]byte, 1000), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Mkdir(filepath.Join(dir, "sub"), 0o700)
	if err := os.WriteFile(filepath.Join(dir, "sub", "b"), make([]byte, 24), 0o600); err != nil {
		t.Fatal(err)
	}
	p := &AppPlan{Items: []PlanItem{{Path: dir, Kind: "data"}, {Path: "/x", Kind: "inventory"}}}
	(&Service{}).MeasurePlanItems(context.Background(), p)
	if s := p.Items[0].Size; s == nil || s.Bytes != 1024 || s.Files != 2 || !s.Complete {
		t.Fatalf("size: %+v", s)
	}
	if p.Items[1].Size != nil {
		t.Fatal("the recovery report is not measured")
	}
}
