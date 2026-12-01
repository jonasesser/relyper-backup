// Package quota is Relyper-owned: the check that refuses a new backup when
// its repository has reached the storage limit the operator set for it.
//
// The backup task (an upstream file) calls Check; the infrastructure
// service, which knows the limits and the measured use, installs the gate
// with SetGate. The package has no dependencies, so the orchestrator can
// import it without import cycles. Without a gate every backup is allowed.
package quota

import "sync"

var (
	mu   sync.RWMutex
	gate func(repoID string) error
)

// SetGate installs the check (nil removes it).
func SetGate(f func(repoID string) error) {
	mu.Lock()
	gate = f
	mu.Unlock()
}

// Check returns an error when a new backup into repoID must not start.
func Check(repoID string) error {
	mu.RLock()
	f := gate
	mu.RUnlock()
	if f == nil {
		return nil
	}
	return f(repoID)
}
