// Relyper-owned: run restic against another location of the same
// repository (relyper #115).
package restic

import "slices"

// WithURI returns a copy of the repository handle that talks to uri with the
// same binary, password, environment and flags.
func (r *Repo) WithURI(uri string) *Repo {
	opts := append(slices.Clone(r.opts), WithEnv("RESTIC_REPOSITORY="+uri))
	return &Repo{cmd: r.cmd, uri: uri, opts: opts}
}
