package infra

import (
	"context"
	"errors"
	"testing"

	"github.com/garethgeorge/backrest/internal/relyper/mailer"
)

type fakeMail struct {
	sent []mailer.Mail
	err  error
}

func (f *fakeMail) Send(_ context.Context, m mailer.Mail) error {
	f.sent = append(f.sent, m)
	return f.err
}

func notifyService(t *testing.T, vars map[string]string) *Service {
	t.Helper()
	for _, k := range []string{"RELYPER_NOTIFY_URLS", "RELYPER_NOTIFY_EMAIL", "RELYPER_SMTP_HOST", "SMTP_HOST", "SMTP_PORT", "SMTP_SECURE", "SMTP_USER", "SMTP_PASS", "SMTP_FROM"} {
		t.Setenv(k, vars[k])
	}
	dir := t.TempDir()
	s, err := New(Deps{DataDir: dir}, SettingsFromEnv(dir))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestNotifyByMail(t *testing.T) {
	s := notifyService(t, map[string]string{"RELYPER_NOTIFY_EMAIL": "ops@example.com", "SMTP_HOST": "mail.example.com", "SMTP_USER": "a@example.com", "SMTP_PASS": "x"})
	if !s.notifies() || s.mail == nil {
		t.Fatal("mail not set up")
	}
	f := &fakeMail{}
	s.mail = f
	s.notify("Backup failed", "details")
	s.notify("Backup failed", "details") // once per hour
	if len(f.sent) != 1 || f.sent[0].To[0] != "ops@example.com" || f.sent[0].Subject != "Backup failed" {
		t.Fatalf("%+v", f.sent)
	}
	f.err = errors.New("535 bad login")
	res, err := s.SendTestNotification("user:test")
	if err != nil || len(res) != 1 || res[0].OK || res[0].Error != "535 bad login" {
		t.Fatalf("%+v %v", res, err)
	}
	for i := 1; i < maxNoteTests; i++ {
		if _, err := s.SendTestNotification("user:test"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.SendTestNotification("user:test"); !errors.Is(err, ErrTooManyNoteTests) {
		t.Fatalf("limit: %v", err)
	}
}

func TestNotifyMailSettings(t *testing.T) {
	// SMTP alone (customer mails) does not notify the operator.
	s := notifyService(t, map[string]string{"SMTP_HOST": "mail.example.com", "SMTP_USER": "a@example.com"})
	if s.notifies() || s.Notifications().MailError != "" {
		t.Fatalf("%+v", s.Notifications())
	}
	if _, err := s.SendTestNotification("user:test"); !errors.Is(err, ErrNoNotifications) {
		t.Fatal(err)
	}
	// A recipient without a mail server is explained, not ignored.
	s = notifyService(t, map[string]string{"RELYPER_NOTIFY_EMAIL": "ops@example.com"})
	res, err := s.SendTestNotification("user:test")
	if s.notifies() || err != nil || len(res) != 1 || res[0].OK || res[0].Error == "" {
		t.Fatalf("%+v %v", res, err)
	}
	// A typo in the recipients sends nothing.
	if s = notifyService(t, map[string]string{"RELYPER_NOTIFY_EMAIL": "ops", "SMTP_HOST": "mail.example.com", "SMTP_USER": "a@example.com"}); s.notifies() || s.Notifications().MailError == "" {
		t.Fatalf("%+v", s.Notifications())
	}
	// The older setting works on its own.
	if s = notifyService(t, map[string]string{"RELYPER_NOTIFY_URLS": "logger://"}); !s.notifies() {
		t.Fatal("RELYPER_NOTIFY_URLS ignored")
	}
	if res, err = s.SendTestNotification("user:test"); err != nil || len(res) != 1 || !res[0].OK {
		t.Fatalf("%+v %v", res, err)
	}
}
