// Relyper-owned file (not part of upstream Backrest).

package api

import (
	v1 "github.com/garethgeorge/backrest/gen/go/v1"
	"google.golang.org/protobuf/proto"
)

// relyperFlowIssues remembers backup flows whose follow-up steps failed: the
// retention cleanup (forget) or a hook. The snapshot of such a backup is
// saved, but the dashboard must not show the plan as fully fine; it shows
// "backed up, with warnings" like the plan's operation tree does.
//
// The summary walks operations newest first. Follow-up operations of a flow
// are always created after its backup operation, so they are seen before it.
type relyperFlowIssues map[int64]bool

// note records op if it is a failed follow-up step of a backup flow.
func (f relyperFlowIssues) note(op *v1.Operation) {
	if op.GetStatus() != v1.OperationStatus_STATUS_ERROR || op.GetFlowId() == 0 {
		return
	}
	if op.GetOperationForget() != nil || op.GetOperationRunHook() != nil {
		f[op.GetFlowId()] = true
	}
}

// adjust returns the backup operation as the dashboard should count it: a
// successful backup whose flow had a failed follow-up step counts as a
// warning. The oplog entry itself is not changed.
func (f relyperFlowIssues) adjust(op *v1.Operation) *v1.Operation {
	if op.GetStatus() != v1.OperationStatus_STATUS_SUCCESS || !f[op.GetFlowId()] {
		return op
	}
	c := proto.Clone(op).(*v1.Operation)
	c.Status = v1.OperationStatus_STATUS_WARNING
	return c
}
