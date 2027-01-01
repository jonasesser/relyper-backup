package infra

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/garethgeorge/backrest/internal/relyper/mailer"
	"github.com/nicholas-fedor/shoutrrr"
	"go.uber.org/zap"
)

// notify sends a message to the RELYPER_NOTIFY_EMAIL recipients and to every
// RELYPER_NOTIFY_URLS target (Shoutrrr URLs:
// e-mail via smtp://, Telegram, Discord, Slack, Microsoft Teams, Matrix,
// ntfy, Gotify, Pushover, generic webhooks and more). The same subject is
// sent at most once per hour so a broken backup does not flood the inbox.
func (s *Service) notify(subject, body string) {
	if !s.notifies() {
		return
	}
	s.mu.Lock()
	if t, ok := s.lastNote[subject]; ok && time.Since(t) < time.Hour {
		s.mu.Unlock()
		return
	}
	s.lastNote[subject] = time.Now()
	s.mu.Unlock()
	if s.mail != nil {
		if err := s.sendMail(subject, body); err != nil {
			zap.S().Warnw("Relyper notification e-mail failed", "error", err)
		}
	}
	msg := subject + "\n\n" + body
	for i, u := range s.s.NotifyURLs {
		if err := shoutrrr.Send(u, msg); err != nil {
			// The URL can contain credentials; log only its position.
			zap.S().Warnw("Relyper notification failed", "target", i+1, "error", redactURLs(err.Error(), s.s.NotifyURLs))
		}
	}
}

func redactURLs(msg string, urls []string) string {
	for _, u := range urls {
		if u != "" {
			msg = strings.ReplaceAll(msg, u, "<notification url>")
		}
	}
	return msg
}

// mailFromEnv reads the recipients and the SMTP account of the operator's
// e-mails. Without recipients nothing is sent and nothing is reported.
func (s *Settings) mailFromEnv() {
	to, err := mailer.ParseRecipients(os.Getenv("RELYPER_NOTIFY_EMAIL"))
	if err != nil {
		s.MailError = "RELYPER_NOTIFY_EMAIL: " + err.Error()
	}
	s.NotifyEmails = to
	cfg, err := mailer.FromEnv(nil)
	switch {
	case err != nil:
		s.MailError = err.Error()
	case cfg == nil && len(to) > 0:
		s.MailError = "no mail server: set SMTP_HOST, SMTP_PORT, SMTP_USER, SMTP_PASS and SMTP_FROM"
	}
	s.Mail = cfg
	if s.MailError != "" {
		zap.S().Errorw("operator e-mail notifications disabled", "error", s.MailError)
	}
}

// notifies reports whether there is any target for notifications.
func (s *Service) notifies() bool { return len(s.s.NotifyURLs) > 0 || s.mail != nil }

func (s *Service) sendMail(subject, body string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	if body == "" {
		body = subject
	}
	return s.mail.Send(ctx, mailer.Mail{To: s.s.NotifyEmails, Subject: subject, Body: body + "\n\n--\nRelyper Backup\n"})
}

// NotificationStatus describes where notifications go, without secrets.
type NotificationStatus struct {
	// Emails are the recipients of RELYPER_NOTIFY_EMAIL.
	Emails []string `json:"emails"`
	// MailServer is "host:port" of the SMTP account; empty if none is set.
	MailServer string `json:"mail_server,omitempty"`
	From       string `json:"from,omitempty"`
	MailError  string `json:"mail_error,omitempty" jsonschema:"why e-mails cannot be sent"`
	// OtherTargets counts the URLs in RELYPER_NOTIFY_URLS.
	OtherTargets int `json:"other_targets"`
	// SuccessToo: successful backups are reported as well.
	SuccessToo bool `json:"success_too"`
}

// Notifications returns the notification settings.
func (s *Service) Notifications() NotificationStatus {
	st := NotificationStatus{Emails: append([]string{}, s.s.NotifyEmails...), MailError: s.s.MailError,
		OtherTargets: len(s.s.NotifyURLs), SuccessToo: s.s.NotifySuccess}
	if c := s.s.Mail; c != nil {
		st.MailServer, st.From = net.JoinHostPort(c.Host, strconv.Itoa(c.Port)), c.From
	}
	return st
}

// NotificationResult is the result of a test for one target.
type NotificationResult struct {
	Target string `json:"target" jsonschema:"the e-mail recipients, or the position in RELYPER_NOTIFY_URLS"`
	OK     bool   `json:"ok"`
	Error  string `json:"error,omitempty" jsonschema:"answer of the mail server or why sending failed"`
}

// maxNoteTests limits test notifications per hour.
const maxNoteTests = 10

// Errors of SendTestNotification.
var (
	ErrNoNotifications  = errors.New("no notifications are set up: set RELYPER_NOTIFY_EMAIL (recipient) and SMTP_HOST, SMTP_PORT, SMTP_USER, SMTP_PASS and SMTP_FROM")
	ErrTooManyNoteTests = errors.New("too many test notifications in the last hour, try again later")
)

// SendTestNotification sends a test message to all configured targets and
// returns the result of each. ErrNoNotifications and ErrTooManyNoteTests
// mean that nothing was sent.
func (s *Service) SendTestNotification(actor string) ([]NotificationResult, error) {
	if !s.notifies() && s.s.MailError == "" {
		return nil, ErrNoNotifications
	}
	now := time.Now()
	s.mu.Lock()
	recent := s.noteTests[:0]
	for _, t := range s.noteTests {
		if now.Sub(t) < time.Hour {
			recent = append(recent, t)
		}
	}
	s.noteTests = recent
	if len(recent) >= maxNoteTests {
		s.mu.Unlock()
		return nil, ErrTooManyNoteTests
	}
	s.noteTests = append(s.noteTests, now)
	s.mu.Unlock()

	var out []NotificationResult
	if s.mail != nil || s.s.MailError != "" {
		r := NotificationResult{Target: "e-mail", OK: true}
		if len(s.s.NotifyEmails) > 0 {
			r.Target = "e-mail to " + strings.Join(s.s.NotifyEmails, ", ")
		}
		if s.mail == nil {
			r.OK, r.Error = false, s.s.MailError
		} else if err := s.sendMail("Relyper Backup: test notification", "This is a test. Notifications by e-mail are set up correctly."); err != nil {
			r.OK, r.Error = false, err.Error()
			zap.S().Warnw("Relyper test e-mail failed", "error", err)
		}
		out = append(out, r)
	}
	for i, u := range s.s.NotifyURLs {
		r := NotificationResult{Target: fmt.Sprintf("RELYPER_NOTIFY_URLS target %d", i+1), OK: true}
		if err := shoutrrr.Send(u, "Relyper Backup: test notification"); err != nil {
			// Errors of these services can contain parts of the URL (tokens).
			r.OK, r.Error = false, "sending failed, see the server log"
			zap.S().Warnw("Relyper test notification failed", "target", i+1, "error", redactURLs(err.Error(), s.s.NotifyURLs))
		}
		out = append(out, r)
	}
	outcome := "ok"
	for _, r := range out {
		if !r.OK {
			outcome = "error"
		}
	}
	s.record(actor, "notify.test", outcome, fmt.Sprintf("%d targets", len(out)))
	return out, nil
}

// coverageChange returns the notification for an app whose coverage became
// a problem or recovered since the last call, or "" when nothing changed.
// The state is kept in memory, so a problem is reported once more after a
// restart.
func (s *Service) coverageChange(appID, name, state string) (subject, body string) {
	s.mu.Lock()
	prev, seen := s.notified[appID]
	s.notified[appID] = state
	s.mu.Unlock()
	bad := func(st string) bool { return stateRank[st] >= stateRank[StateStale] }
	switch {
	case bad(state) && state != prev:
		return "Relyper Backup: " + name + " is " + state, "App " + appID + " coverage: " + state + ". Open the Infrastructure page for details."
	case seen && bad(prev) && !bad(state):
		return "Relyper Backup: " + name + " is protected again", "App " + appID + " coverage: " + state + "."
	}
	return "", ""
}
