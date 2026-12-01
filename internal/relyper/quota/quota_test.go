package quota

import (
	"errors"
	"testing"
)

func TestCheck(t *testing.T) {
	if err := Check("r"); err != nil {
		t.Fatal(err)
	}
	SetGate(func(repo string) error {
		if repo == "full" {
			return errors.New("full")
		}
		return nil
	})
	defer SetGate(nil)
	if Check("r") != nil || Check("full") == nil {
		t.Fatal("gate not applied")
	}
}
