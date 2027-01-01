// Package mailer is Relyper-owned: the SMTP account of this server and a
// small sender. Customer mails (package portal) and the operator's
// notifications (package infra) use it.
package mailer

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"net/smtp"
	"os"
	"strconv"
	"strings"
	"time"
)

// DefaultFromName is used when the sender setting is a bare address.
const DefaultFromName = "Relyper Backup"

// Config is the SMTP account.
type Config struct {
	Host     string
	Port     int
	Username string
	Password string
	From     string
	TLS      string // starttls, tls, none
	// SkipVerify accepts any certificate (SMTP_TLS_REJECT_UNAUTHORIZED=false).
	SkipVerify bool
}

// FromEnv reads the SMTP account; nil when none is set. Two sets of names
// are understood: RELYPER_SMTP_* and, when RELYPER_SMTP_HOST is not set,
// SMTP_* as other Relyper services use them (SMTP_HOST, SMTP_PORT,
// SMTP_SECURE, SMTP_USER, SMTP_PASS, SMTP_FROM,
// SMTP_TLS_REJECT_UNAUTHORIZED). The sets are never mixed, so a password is
// never sent to the server of the other set.
func FromEnv(getenv func(string) string) (*Config, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	get := func(k string) string { return strings.TrimSpace(getenv(k)) }
	if get("RELYPER_SMTP_HOST") != "" {
		c := &Config{Host: get("RELYPER_SMTP_HOST"), Username: get("RELYPER_SMTP_USERNAME"), Password: getenv("RELYPER_SMTP_PASSWORD"),
			From: get("RELYPER_SMTP_FROM"), TLS: strings.ToLower(get("RELYPER_SMTP_TLS"))}
		if f := get("RELYPER_SMTP_PASSWORD_FILE"); f != "" {
			b, err := os.ReadFile(f)
			if err != nil {
				return nil, fmt.Errorf("RELYPER_SMTP_PASSWORD_FILE: %w", err)
			}
			c.Password = strings.TrimSpace(string(b))
		}
		return c.finish("RELYPER_SMTP_", get("RELYPER_SMTP_PORT"))
	}
	if get("SMTP_HOST") == "" {
		return nil, nil
	}
	c := &Config{Host: get("SMTP_HOST"), Username: get("SMTP_USER"), Password: getenv("SMTP_PASS"), From: get("SMTP_FROM")}
	if c.From == "" {
		c.From = c.Username
	}
	// SMTP_SECURE=true is TLS from the start. Otherwise STARTTLS is required:
	// the password never goes out unencrypted.
	if strings.EqualFold(get("SMTP_SECURE"), "true") || get("SMTP_PORT") == "465" {
		c.TLS = "tls"
	}
	switch strings.ToLower(get("SMTP_TLS_REJECT_UNAUTHORIZED")) {
	case "false", "0", "no":
		c.SkipVerify = true
	}
	return c.finish("SMTP_", get("SMTP_PORT"))
}

// finish applies the defaults and checks the values.
func (c *Config) finish(prefix, port string) (*Config, error) {
	if c.TLS == "" {
		c.TLS = "starttls"
	}
	switch c.TLS {
	case "starttls", "tls":
	case "none":
		if !isLoopbackHost(c.Host) {
			return nil, errors.New("RELYPER_SMTP_TLS=none is only allowed for localhost")
		}
	default:
		return nil, errors.New("RELYPER_SMTP_TLS must be starttls, tls or none")
	}
	c.Port = 587
	if c.TLS == "tls" {
		c.Port = 465
	}
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return nil, errors.New(prefix + "PORT must be a port number")
		}
		c.Port = n
	}
	a, err := mail.ParseAddress(c.From)
	if err != nil || strings.ContainsAny(c.From, "\r\n") {
		return nil, errors.New(prefix + "FROM must be an e-mail address")
	}
	if a.Name == "" {
		a.Name = DefaultFromName
	}
	c.From = a.String()
	return c, nil
}

// ParseRecipients splits a list of addresses separated by commas,
// semicolons or spaces.
func ParseRecipients(list string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, f := range strings.FieldsFunc(list, func(r rune) bool { return strings.ContainsRune(",; \t\r\n", r) }) {
		a, err := mail.ParseAddress(f)
		if err != nil {
			return nil, fmt.Errorf("%q is not an e-mail address", f)
		}
		if !seen[a.Address] {
			seen[a.Address] = true
			out = append(out, a.Address)
		}
	}
	return out, nil
}

// Scrub removes the password, also in the encoded form of the SMTP login,
// from a message of the mail server.
func (c *Config) Scrub(msg string) string {
	if c.Password == "" {
		return msg
	}
	for _, secret := range []string{
		base64.StdEncoding.EncodeToString([]byte("\x00" + c.Username + "\x00" + c.Password)),
		base64.StdEncoding.EncodeToString([]byte(c.Password)),
		c.Password,
	} {
		msg = strings.ReplaceAll(msg, secret, "<password>")
	}
	return msg
}

// certHint explains certificate errors, which usually mean that an internal
// host name is used.
func certHint(err error) error {
	var v *tls.CertificateVerificationError
	var h x509.HostnameError
	if errors.As(err, &v) || errors.As(err, &h) {
		return fmt.Errorf("%w (use the host name in the mail server's certificate, usually its public name)", err)
	}
	return err
}

func isLoopbackHost(h string) bool {
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// Mail is one message.
type Mail struct {
	To      []string
	Subject string
	Body    string
}

// Sender delivers mail.
type Sender interface {
	Send(ctx context.Context, m Mail) error
}

// SMTPSender sends through an SMTP server.
type SMTPSender struct{ Cfg *Config }

func headerSafe(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
}

// Build returns the RFC 5322 message.
func (m Mail) Build(from string, now time.Time) []byte {
	var b strings.Builder
	b.WriteString("From: " + headerSafe(from) + "\r\n")
	b.WriteString("To: " + headerSafe(strings.Join(m.To, ", ")) + "\r\n")
	b.WriteString("Subject: " + mime(headerSafe(m.Subject)) + "\r\n")
	b.WriteString("Date: " + now.Format(time.RFC1123Z) + "\r\n")
	b.WriteString("MIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: 8bit\r\n")
	b.WriteString("Auto-Submitted: auto-generated\r\n\r\n")
	body := strings.ReplaceAll(strings.ReplaceAll(m.Body, "\r\n", "\n"), "\n", "\r\n")
	// Dot-stuffing is done by net/smtp's data writer.
	b.WriteString(body)
	if !strings.HasSuffix(body, "\r\n") {
		b.WriteString("\r\n")
	}
	return []byte(b.String())
}

func mime(s string) string {
	for _, r := range s {
		if r > 0x7e {
			return "=?utf-8?q?" + qEncode(s) + "?="
		}
	}
	return s
}

func qEncode(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		switch {
		case c == ' ':
			b.WriteByte('_')
		case (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '.':
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "=%02X", c)
		}
	}
	return b.String()
}

// Send delivers one message.
func (s *SMTPSender) Send(ctx context.Context, m Mail) error {
	c := s.Cfg
	addr := net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	d := &net.Dialer{}
	var conn net.Conn
	var err error
	tlsCfg := &tls.Config{ServerName: c.Host, MinVersion: tls.VersionTLS12, InsecureSkipVerify: c.SkipVerify}
	if c.TLS == "tls" {
		conn, err = (&tls.Dialer{NetDialer: d, Config: tlsCfg}).DialContext(ctx, "tcp", addr)
	} else {
		conn, err = d.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("connect to %s: %w", addr, certHint(err))
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	cl, err := smtp.NewClient(conn, c.Host)
	if err != nil {
		conn.Close()
		return fmt.Errorf("smtp: %w", err)
	}
	defer cl.Close()
	if c.TLS == "starttls" {
		if ok, _ := cl.Extension("STARTTLS"); !ok {
			return errors.New("server does not offer STARTTLS")
		}
		if err := cl.StartTLS(tlsCfg); err != nil {
			return fmt.Errorf("starttls: %w", certHint(err))
		}
	}
	if c.Username != "" {
		// PlainAuth refuses to send the password without TLS, except to localhost.
		if err := cl.Auth(smtp.PlainAuth("", c.Username, c.Password, c.Host)); err != nil {
			return fmt.Errorf("authentication failed: %s", c.Scrub(err.Error()))
		}
	}
	from, _ := mail.ParseAddress(c.From)
	if err := cl.Mail(from.Address); err != nil {
		return fmt.Errorf("mail from: %w", err)
	}
	for _, to := range m.To {
		if err := cl.Rcpt(to); err != nil {
			return fmt.Errorf("rcpt: %w", err)
		}
	}
	w, err := cl.Data()
	if err != nil {
		return fmt.Errorf("data: %w", err)
	}
	if _, err := w.Write(m.Build(c.From, time.Now())); err != nil {
		return fmt.Errorf("data: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("data: %w", err)
	}
	return cl.Quit()
}
