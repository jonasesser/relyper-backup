package infra

import (
	"reflect"
	"testing"
)

func TestPackIDsIn(t *testing.T) {
	full := "e0400f92b9f6d2c26775fc1d53bd138d72b14879200b676f215ce60afb5f690d"
	text := `restic: Load(<data/e6e045a1f7>, 311399, 3156107) returned error / Load(<data/e6e045a1f7>, 1, 2) failed / Load(<data/9bb0aff82b>, 3, 4)
The repository contains damaged pack files. ...
restic repair packs ` + full + `
pack ` + full + `: not referenced`
	got := packIDsIn(text)
	want := []string{"e6e045a1f7", "9bb0aff82b", full}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	// JSON of a stored record keeps "<" unescaped.
	if ids := packIDsIn(jsonText(VerifyRecord{Error: "Load(<data/abcdef0123>, 1, 2)"})); len(ids) != 1 || ids[0] != "abcdef0123" {
		t.Fatalf("from JSON: %v", ids)
	}
}
