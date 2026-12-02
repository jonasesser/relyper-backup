package lockrepair

import "testing"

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
