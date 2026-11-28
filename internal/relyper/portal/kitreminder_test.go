package portal

import (
	"context"
	"strings"
	"testing"
	"time"

	v1 "github.com/garethgeorge/backrest/gen/go/v1"
	"github.com/garethgeorge/backrest/internal/relyper/tenant"
)

// Customers without a recovery kit get a reminder a day after they were
// created, then weekly, also across restarts, until every repository has a
// kit; the portal lists the missing kit under "Needs attention".
func TestKitReminders(t *testing.T) {
	f := newFixture(t)
	f.store.SetNotify("acme", tenant.Notify{Recipients: []string{"ops@acme.example"}})
	f.store.SetNotify("beta", tenant.Notify{Recipients: []string{"ops@beta.example"}})
	f.store.SetKit("beta", tenant.Kit{Repo: "beta-repo", KeyID: "abcd1234", CreatedAt: time.Now()})
	snd := &fakeSender{}
	now := time.Now()
	newNotifier := func() *Notifier {
		n := &Notifier{Store: f.store, Config: func() (*v1.Config, error) { return f.cfg, nil }, OpLog: f.ol, Sender: snd, Now: func() time.Time { return now }, KitReminders: true}
		n.init()
		return n
	}
	n := newNotifier()
	drain := func() {
		for {
			select {
			case m := <-n.queue:
				_ = snd.Send(context.Background(), m)
			default:
				return
			}
		}
	}
	n.CheckKits()
	drain()
	if len(snd.sent) != 0 {
		t.Fatalf("reminder before the grace period: %+v", snd.sent)
	}
	now = now.Add(25 * time.Hour)
	n.CheckKits()
	n.CheckKits()
	drain()
	if len(snd.sent) != 1 || snd.sent[0].To[0] != "ops@acme.example" || !strings.Contains(snd.sent[0].Body, "acme-repo") || strings.Contains(snd.sent[0].Body, secretPW) {
		t.Fatalf("first reminder: %+v", snd.sent)
	}
	// A restart does not send it again; a week later it comes again.
	n = newNotifier()
	now = now.Add(24 * time.Hour)
	n.CheckKits()
	drain()
	if len(snd.sent) != 1 {
		t.Fatalf("reminder after restart: %d", len(snd.sent))
	}
	now = now.Add(7 * 24 * time.Hour)
	n.CheckKits()
	drain()
	if len(snd.sent) != 2 {
		t.Fatalf("weekly reminder: %d", len(snd.sent))
	}
	// With a kit: no more reminders.
	f.store.SetKit("acme", tenant.Kit{Repo: "acme-repo", KeyID: "ef567890", CreatedAt: now})
	now = now.Add(8 * 24 * time.Hour)
	n.CheckKits()
	drain()
	if len(snd.sent) != 2 {
		t.Fatalf("reminder despite kit: %d", len(snd.sent))
	}
	// Off without the portal.
	n.KitReminders = false
	f.store.Update("acme", func(x *tenant.Tenant) error { x.Kits = nil; return nil })
	now = now.Add(8 * 24 * time.Hour)
	n.CheckKits()
	drain()
	if len(snd.sent) != 2 {
		t.Fatalf("reminder with the portal off: %d", len(snd.sent))
	}

	// The portal lists the missing kit (when kits can be made).
	f.h.d.Kits = &Kits{Store: f.store}
	_, ov, raw := f.call(t, "acme:backup_customer", "GET", "overview", nil)
	probs := ov["problems"].([]any)
	if len(probs) != 1 || probs[0].(map[string]any)["state"] != StateNoKit || probs[0].(map[string]any)["repo"] != "acme-repo" {
		t.Fatalf("overview problems: %s", raw)
	}
	_, ov, _ = f.call(t, "beta:backup_customer", "GET", "overview", nil)
	for _, p := range ov["problems"].([]any) {
		if p.(map[string]any)["state"] == StateNoKit {
			t.Fatal("beta has a kit")
		}
	}
}
