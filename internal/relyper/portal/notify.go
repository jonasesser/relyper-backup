package portal

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	v1 "github.com/garethgeorge/backrest/gen/go/v1"
	"github.com/garethgeorge/backrest/internal/oplog"
	"github.com/garethgeorge/backrest/internal/relyper/mailer"
	"github.com/garethgeorge/backrest/internal/relyper/tenant"
	"go.uber.org/zap"
)

// The mail transport lives in package mailer: the same settings serve
// customer mails and the operator's notifications.
type (
	// SMTPConfig is the SMTP account of this server.
	SMTPConfig = mailer.Config
	// Mail is one message.
	Mail = mailer.Mail
	// Sender delivers mail.
	Sender = mailer.Sender
	// SMTPSender sends through an SMTP server.
	SMTPSender = mailer.SMTPSender
)

// SMTPConfigFromEnv returns nil when no SMTP server is set.
func SMTPConfigFromEnv(getenv func(string) string) (*SMTPConfig, error) {
	return mailer.FromEnv(getenv)
}

// Notifier mails tenants about their backups. The operation log is the
// source of truth: only final states of backup operations of assigned plans
// are reported.
type Notifier struct {
	Store      *tenant.Store
	Config     func() (*v1.Config, error)
	OpLog      *oplog.OpLog
	Sender     Sender
	StaleAfter time.Duration
	// PortalURL is put into mails ("open the portal"); may be empty.
	PortalURL string
	// KitReminders mails customers weekly while a repository has no
	// recovery kit (only when the portal, where kits are made, is on).
	KitReminders bool
	Now          func() time.Time

	mu    sync.Mutex
	sent  map[int64]time.Time // operation ID -> sent
	stale map[string]bool     // tenant/plan -> stale mail sent
	queue chan Mail
	once  sync.Once
	sub   oplog.Subscription
}

func (n *Notifier) init() {
	n.once.Do(func() {
		if n.Now == nil {
			n.Now = time.Now
		}
		if n.StaleAfter <= 0 {
			n.StaleAfter = 36 * time.Hour
		}
		n.sent = map[int64]time.Time{}
		n.stale = map[string]bool{}
		n.queue = make(chan Mail, 200)
	})
}

// Start subscribes to the operation log and runs the sender and the hourly
// stale check until ctx ends.
func (n *Notifier) Start(ctx context.Context) {
	n.init()
	n.sub = func(ops []*v1.Operation, ev oplog.OperationEvent) {
		if ev == oplog.OPERATION_DELETED {
			return
		}
		for _, op := range ops {
			n.HandleOperation(op)
		}
	}
	if n.OpLog != nil {
		n.OpLog.Subscribe(oplog.Query{}, &n.sub)
	}
	go func() {
		<-ctx.Done()
		if n.OpLog != nil {
			_ = n.OpLog.Unsubscribe(&n.sub)
		}
	}()
	go n.run(ctx)
	go func() {
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		n.CheckStale()
		n.CheckKits()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				n.CheckStale()
				n.CheckKits()
			}
		}
	}()
}

func (n *Notifier) run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case m := <-n.queue:
			n.deliver(ctx, m)
		}
	}
}

func (n *Notifier) deliver(ctx context.Context, m Mail) {
	if err := n.Sender.Send(ctx, m); err != nil {
		// The error never contains the SMTP password (auth errors are generic).
		zap.S().Warnw("customer notification failed", "recipients", len(m.To), "error", err)
	}
}

func (n *Notifier) enqueue(m Mail) {
	select {
	case n.queue <- m:
	default:
		zap.S().Warnw("customer notification queue full, mail dropped", "subject", m.Subject)
	}
}

// eventFor maps a final backup operation to a notification event.
func eventFor(op *v1.Operation) string {
	b := op.GetOperationBackup()
	if b == nil || b.GetDryRun() {
		return ""
	}
	switch op.GetStatus() {
	case v1.OperationStatus_STATUS_ERROR:
		return tenant.EventFailure
	case v1.OperationStatus_STATUS_WARNING:
		return tenant.EventWarning
	case v1.OperationStatus_STATUS_SUCCESS:
		return tenant.EventSuccess
	}
	return ""
}

// HandleOperation queues a mail for a finished backup of a tenant's plan.
func (n *Notifier) HandleOperation(op *v1.Operation) {
	n.init()
	event := eventFor(op)
	if event == "" {
		return
	}
	t, ok := n.Store.OwnerOfPlan(op.GetPlanId())
	if !ok || t.Suspended || !t.Notify.Has(event) || len(t.Notify.Recipients) == 0 {
		return
	}
	cfg, err := n.Config()
	if err != nil {
		return
	}
	s := newScope(cfg, t)
	p := s.plan(op.GetPlanId())
	if p == nil || !s.opBelongs(p, op) {
		return
	}
	n.mu.Lock()
	if _, done := n.sent[op.GetId()]; done {
		n.mu.Unlock()
		return
	}
	now := n.Now()
	n.sent[op.GetId()] = now
	for id, at := range n.sent {
		if now.Sub(at) > 48*time.Hour {
			delete(n.sent, id)
		}
	}
	if event != tenant.EventFailure {
		delete(n.stale, t.ID+"/"+p.GetId())
	}
	n.mu.Unlock()
	n.enqueue(n.runMail(t, p, op, event, NewScrubber(cfg)))
}

func (n *Notifier) footer() string {
	s := "\n--\nRelyper Backup. You receive this mail because your address is a recipient in the customer portal."
	if n.PortalURL != "" {
		s += "\nPortal: " + n.PortalURL
	}
	return s + "\n"
}

func (n *Notifier) runMail(t *tenant.Tenant, p *v1.Plan, op *v1.Operation, event string, sc *Scrubber) Mail {
	rv := runView(op, sc)
	word := map[string]string{tenant.EventFailure: "failed", tenant.EventWarning: "finished with warnings", tenant.EventSuccess: "succeeded"}[event]
	var b strings.Builder
	fmt.Fprintf(&b, "Backup of plan %s %s.\n\n", p.GetId(), word)
	fmt.Fprintf(&b, "Customer:  %s\n", t.Name)
	fmt.Fprintf(&b, "Plan:      %s\n", p.GetId())
	fmt.Fprintf(&b, "Started:   %s\n", time.UnixMilli(rv.StartedAt).UTC().Format(time.RFC1123))
	if rv.EndedAt > 0 {
		fmt.Fprintf(&b, "Finished:  %s\n", time.UnixMilli(rv.EndedAt).UTC().Format(time.RFC1123))
	}
	if rv.SnapshotID != "" {
		fmt.Fprintf(&b, "Snapshot:  %s\n", rv.SnapshotID)
	}
	if rv.BytesTotal > 0 {
		fmt.Fprintf(&b, "Processed: %s, added %s\n", humanBytes(rv.BytesTotal), humanBytes(rv.BytesAdded))
	}
	if rv.Errors > 0 {
		fmt.Fprintf(&b, "Unreadable files: %d\n", rv.Errors)
	}
	if rv.Message != "" {
		fmt.Fprintf(&b, "\nMessage: %s\n", rv.Message)
	}
	return Mail{To: t.Notify.Recipients, Subject: "Relyper Backup: " + p.GetId() + " " + word, Body: b.String() + n.footer()}
}

// CheckStale mails once per plan when a scheduled plan had no successful
// backup for StaleAfter, and allows the next mail after it recovered.
func (n *Notifier) CheckStale() {
	n.init()
	cfg, err := n.Config()
	if err != nil {
		return
	}
	h := &Handler{d: Deps{OpLog: n.OpLog, StaleAfter: n.StaleAfter, Now: n.Now}}
	for _, t := range n.Store.List() {
		if t.Suspended {
			continue
		}
		s := newScope(cfg, t)
		for _, p := range s.plans {
			key := t.ID + "/" + p.GetId()
			state := planState(p, h.summarize(s, p), n.Now(), n.StaleAfter)
			n.mu.Lock()
			already := n.stale[key]
			if state == StateStale {
				n.stale[key] = true
			} else if state == StateOK || state == StateWarning {
				delete(n.stale, key)
			}
			n.mu.Unlock()
			if state != StateStale || already || !t.Notify.Has(tenant.EventStale) || len(t.Notify.Recipients) == 0 {
				continue
			}
			body := fmt.Sprintf("Plan %s had no successful backup for more than %d hours.\n\nCustomer: %s\n", p.GetId(), int(n.StaleAfter.Hours()), t.Name)
			n.enqueue(Mail{To: t.Notify.Recipients, Subject: "Relyper Backup: " + p.GetId() + " has no recent backup", Body: body + n.footer()})
		}
	}
}

// StateNoKit marks a repository without a recovery kit.
const StateNoKit = "no_kit"

// NoKitMessage explains a missing recovery kit to customers.
const NoKitMessage = "No recovery kit yet. Without it only our server can open your backups; if that server and its configuration were lost, your backups could not be restored. An administrator of your company creates the kit under \"Storage and recovery kits\"."

// Kit reminders: the first one a day after the customer was created, then
// weekly while a repository has no kit. The time is kept in the tenant, so
// restarts do not send it again.
const (
	kitGrace    = 24 * time.Hour
	kitInterval = 7 * 24 * time.Hour
)

// CheckKits mails customers whose repositories have no recovery kit. It is
// a safety warning and not one of the events customers can switch off.
func (n *Notifier) CheckKits() {
	n.init()
	if !n.KitReminders {
		return
	}
	now := n.Now()
	for _, t := range n.Store.List() {
		missing := t.ReposWithoutKit()
		if t.Suspended || len(missing) == 0 || len(t.Notify.Recipients) == 0 ||
			now.Sub(t.CreatedAt) < kitGrace || (!t.KitReminderAt.IsZero() && now.Sub(t.KitReminderAt) < kitInterval) {
			continue
		}
		if _, err := n.Store.Update(t.ID, func(x *tenant.Tenant) error { x.KitReminderAt = now.UTC(); return nil }); err != nil {
			zap.S().Warnw("kit reminder not recorded", "tenant", t.ID, "error", err)
			continue
		}
		var b strings.Builder
		fmt.Fprintf(&b, "Your backups in %s have no recovery kit yet.\n\n", strings.Join(missing, ", "))
		b.WriteString("The recovery kit holds your own key. With it you can restore your data with the plain restic tool, also without us. ")
		b.WriteString("Without it only our server can open your backups; if that server and its configuration were lost, your backups could not be restored.\n\n")
		b.WriteString("An administrator of your company creates the kit in the portal under \"Storage and recovery kits\". It is shown only once: keep it in a safe place, e.g. a password manager.\n\n")
		b.WriteString("We remind you once a week until every repository has a kit.\n")
		fmt.Fprintf(&b, "\nCustomer: %s\n", t.Name)
		n.enqueue(Mail{To: t.Notify.Recipients, Subject: "Relyper Backup: please create your recovery kit", Body: b.String() + n.footer()})
	}
}

// SendTest sends a test mail synchronously.
func (n *Notifier) SendTest(t *tenant.Tenant) error {
	n.init()
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	err := n.Sender.Send(ctx, Mail{To: t.Notify.Recipients, Subject: "Relyper Backup: test mail",
		Body: "This is a test mail for " + t.Name + ". Notifications are set up correctly.\n" + n.footer()})
	if err != nil {
		zap.S().Warnw("customer test mail failed", "tenant", t.ID, "error", err)
	}
	return err
}

func humanBytes(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(b)/float64(div), "KMGTPE"[exp])
}
