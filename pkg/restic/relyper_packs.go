// Relyper-owned: list pack files and repair packs that cannot be read
// (relyper #107).
package restic

import (
	"bytes"
	"context"
	"io"
	"strings"
)

// ListPacks returns the IDs of all pack files in the repository.
func (r *Repo) ListPacks(ctx context.Context, opts ...GenericOption) ([]string, error) {
	errorCollector := errorMessageCollector{}
	out := bytes.NewBuffer(nil)
	cmd := r.commandWithContext(ctx, []string{"list", "packs", "--no-lock"}, opts...)
	r.handleOutput(cmd, withAllTo(&errorCollector), withStdOutTo(out), withLogWriterFromContext(ctx))
	if err := cmd.Run(); err != nil {
		return nil, errorCollector.AddCmdOutputToError(cmd, err)
	}
	var ids []string
	for _, id := range strings.Fields(out.String()) {
		if len(id) == 64 && strings.Trim(id, "0123456789abcdef") == "" {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// RepairPacks runs "restic repair packs": it copies the blobs that can
// still be read out of the given packs, drops the packs from the index and
// deletes them. Data that could not be read is uploaded again by the next
// backup of the same files. It needs an exclusive lock. restic keeps a copy
// of every repaired pack in the working directory dir.
func (r *Repo) RepairPacks(ctx context.Context, ids []string, dir string, output io.Writer, opts ...GenericOption) error {
	cmd := r.commandWithContext(ctx, append([]string{"repair", "packs"}, ids...), opts...)
	cmd.Dir = dir
	errorCollector := errorMessageCollector{}
	r.handleOutput(cmd, withStdOutTo(output), withAllTo(&errorCollector), withLogWriterFromContext(ctx))
	if err := cmd.Run(); err != nil {
		return errorCollector.AddCmdOutputToError(cmd, err)
	}
	return nil
}
