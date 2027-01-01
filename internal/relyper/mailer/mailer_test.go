package mailer

import (
	"bufio"
	"context"
	"encoding/base64"
	"net"
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestFromEnvSharedNames(t *testing.T) {
	pass := `p@s#/x%+y:&? "$1`
	c, err := FromEnv(env(map[string]string{"SMTP_HOST": "mail.example.com", "SMTP_PORT": "587", "SMTP_SECURE": "false",
		"SMTP_USER": "noreply@example.com", "SMTP_PASS": pass, "SMTP_FROM": "noreply@example.com"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.Password != pass || c.Port != 587 || c.TLS != "starttls" || c.SkipVerify || c.From != `"Relyper Backup" <noreply@example.com>` {
		t.Fatalf("%+v", c)
	}
	c, err = FromEnv(env(map[string]string{"SMTP_HOST": "mail", "SMTP_SECURE": "true", "SMTP_USER": "a@example.com", "SMTP_TLS_REJECT_UNAUTHORIZED": "false"}))
	if err != nil || c.Port != 465 || c.TLS != "tls" || !c.SkipVerify || !strings.Contains(c.From, "a@example.com") {
		t.Fatalf("%+v %v", c, err)
	}
	if c, err = FromEnv(env(nil)); c != nil || err != nil {
		t.Fatalf("no settings: %+v %v", c, err)
	}
	for _, m := range []map[string]string{
		{"SMTP_HOST": "mail", "SMTP_USER": "not-an-address"},
		{"SMTP_HOST": "mail", "SMTP_USER": "a@example.com", "SMTP_PORT": "abc"},
	} {
		if _, err := FromEnv(env(m)); err == nil {
			t.Errorf("accepted %v", m)
		}
	}
}

func TestFromEnvRelyperNamesWinAndAreNotMixed(t *testing.T) {
	c, err := FromEnv(env(map[string]string{"RELYPER_SMTP_HOST": "a.example.com", "RELYPER_SMTP_FROM": "Ops <ops@example.com>",
		"SMTP_HOST": "b.example.com", "SMTP_USER": "b", "SMTP_PASS": "secret-b", "SMTP_TLS_REJECT_UNAUTHORIZED": "false"}))
	if err != nil || c.Host != "a.example.com" || c.Username != "" || c.Password != "" || c.SkipVerify || c.From != `"Ops" <ops@example.com>` {
		t.Fatalf("%+v %v", c, err)
	}
}

func TestParseRecipients(t *testing.T) {
	got, err := ParseRecipients(" a@example.com, b+x@example.com;a@example.com ")
	if err != nil || strings.Join(got, " ") != "a@example.com b+x@example.com" {
		t.Fatalf("%v %v", got, err)
	}
	if _, err := ParseRecipients("a@example.com, nope"); err == nil {
		t.Fatal("invalid address accepted")
	}
}

// fakeServer answers one SMTP session and returns what it received.
func fakeServer(t *testing.T, authReply func(line string) string) (port int, got chan string) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	got = make(chan string, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		var all strings.Builder
		defer func() { got <- all.String() }()
		say := func(s string) { _, _ = c.Write([]byte(s + "\r\n")) }
		say("220 test")
		data := false
		sc := bufio.NewScanner(c)
		for sc.Scan() {
			line := sc.Text()
			all.WriteString(line + "\n")
			switch {
			case data:
				if line == "." {
					data = false
					say("250 ok")
				}
			case strings.HasPrefix(line, "EHLO"):
				say("250-test")
				say("250 AUTH PLAIN")
			case strings.HasPrefix(line, "AUTH"):
				say(authReply(line))
			case line == "DATA":
				data = true
				say("354 go")
			case line == "QUIT":
				say("221 bye")
				return
			default:
				say("250 ok")
			}
		}
	}()
	return l.Addr().(*net.TCPAddr).Port, got
}

func TestSendPasswordWithSpecialCharacters(t *testing.T) {
	port, got := fakeServer(t, func(string) string { return "235 ok" })
	pass := "p@s#/x%+y:&?ü"
	s := &SMTPSender{Cfg: &Config{Host: "127.0.0.1", Port: port, Username: "u@example.com", Password: pass, From: "a@example.com", TLS: "none"}}
	if err := s.Send(context.Background(), Mail{To: []string{"b@example.com"}, Subject: "S", Body: "B"}); err != nil {
		t.Fatal(err)
	}
	all := <-got
	if !strings.Contains(all, base64.StdEncoding.EncodeToString([]byte("\x00u@example.com\x00"+pass))) || !strings.Contains(all, "RCPT TO:<b@example.com>") {
		t.Fatal(all)
	}
}

func TestSendShowsServerAnswerWithoutPassword(t *testing.T) {
	port, _ := fakeServer(t, func(line string) string {
		return "535 5.7.8 bad login " + strings.TrimPrefix(line, "AUTH PLAIN ") + " s3cret"
	})
	s := &SMTPSender{Cfg: &Config{Host: "127.0.0.1", Port: port, Username: "u", Password: "s3cret", From: "a@example.com", TLS: "none"}}
	err := s.Send(context.Background(), Mail{To: []string{"b@example.com"}})
	if err == nil || !strings.Contains(err.Error(), "5.7.8 bad login") {
		t.Fatalf("server answer missing: %v", err)
	}
	if strings.Contains(err.Error(), "s3cret") || strings.Contains(err.Error(), base64.StdEncoding.EncodeToString([]byte("\x00u\x00s3cret"))) {
		t.Fatalf("password leaked: %v", err)
	}
}

func TestSendRefusesPlaintext(t *testing.T) {
	port, got := fakeServer(t, func(string) string { return "235 ok" })
	s := &SMTPSender{Cfg: &Config{Host: "127.0.0.1", Port: port, Username: "u", Password: "p", From: "a@example.com", TLS: "starttls"}}
	if err := s.Send(context.Background(), Mail{To: []string{"b@example.com"}}); err == nil {
		t.Fatal("sent without STARTTLS")
	}
	if strings.Contains(<-got, "AUTH") {
		t.Fatal("password sent without encryption")
	}
}
