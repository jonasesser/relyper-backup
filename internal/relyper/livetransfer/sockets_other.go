// Relyper-owned file (not part of upstream Backrest).

//go:build !linux

package livetransfer

import "errors"

// treeSentBytes is only implemented on Linux (the Docker image). Elsewhere
// the sent bytes stay unknown and the UI shows only restic's own figures.
func treeSentBytes(root int) (map[uint64]uint64, error) {
	return nil, errors.New("sent bytes are only measured on Linux")
}
