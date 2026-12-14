// SPDX-License-Identifier: MPL-2.0

package notify

import (
	"bufio"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"strconv"
	"strings"
	"testing"
	"time"
)

// fakeSMTP accepts one message and returns it.
func fakeSMTP(t *testing.T, rcptCode int) (string, <-chan string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	got := make(chan string, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		r := bufio.NewReader(conn)
		say := func(s string) { _, _ = io.WriteString(conn, s+"\r\n") }
		say("220 fake ESMTP")
		var data strings.Builder
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			cmd := strings.ToUpper(strings.TrimSpace(line))
			switch {
			case strings.HasPrefix(cmd, "EHLO"):
				say("250-fake")
				say("250 8BITMIME")
			case strings.HasPrefix(cmd, "MAIL"):
				say("250 ok")
			case strings.HasPrefix(cmd, "RCPT"):
				say(strconv.Itoa(rcptCode) + " rcpt")
			case cmd == "DATA":
				say("354 go")
				for {
					l, err := r.ReadString('\n')
					if err != nil || l == ".\r\n" {
						break
					}
					data.WriteString(l)
				}
				say("250 queued")
				got <- data.String()
			case cmd == "QUIT":
				say("221 bye")
				return
			default:
				say("250 ok")
			}
		}
	}()
	return ln.Addr().String(), got
}

func TestSMTPSender(t *testing.T) {
	addr, got := fakeSMTP(t, 250)
	host, port, _ := net.SplitHostPort(addr)
	p, _ := strconv.Atoi(port)
	s := &SMTPSender{Host: host, Port: p, From: mail.Address{Name: "GoMnom", Address: "gomnom@example.org"}, TLS: SMTPNone}
	m := MailFromMessage(Render(EventPlanPublished, "de", Data{Household: "Zuhause", Week: "2026-W51"}), Footer("de"))
	m.Text += "\n\n<script>alert(1)</script>"
	if err := s.Send(context.Background(), "anna@example.org", m); err != nil {
		t.Fatal(err)
	}
	raw := <-got
	msg, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	subject, _ := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
	if subject != "Zuhause: Wochenplan KW 51 steht" || msg.Header.Get("Auto-Submitted") != "auto-generated" {
		t.Fatalf("headers: %v %q", msg.Header, subject)
	}
	_, params, _ := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	parts := multipart.NewReader(msg.Body, params["boundary"])
	var bodies []string
	for {
		part, err := parts.NextPart()
		if err != nil {
			break
		}
		b, _ := io.ReadAll(part) // quoted-printable is decoded by the reader
		bodies = append(bodies, part.Header.Get("Content-Type")+"\n"+string(b))
	}
	if len(bodies) != 2 || !strings.Contains(bodies[0], "Plan und Einkaufsliste") || !strings.Contains(bodies[1], "&lt;script&gt;") {
		t.Fatalf("parts: %q", bodies)
	}
	if strings.Contains(bodies[1], "http") && strings.Contains(bodies[1], "src=") {
		t.Fatal("html refers to external resources")
	}
}

func TestSMTPPermanentErrors(t *testing.T) {
	addr, _ := fakeSMTP(t, 550)
	host, port, _ := net.SplitHostPort(addr)
	p, _ := strconv.Atoi(port)
	s := &SMTPSender{Host: host, Port: p, From: mail.Address{Address: "gomnom@example.org"}, TLS: SMTPNone}
	err := s.Send(context.Background(), "nobody@example.org", Mail{Subject: "x", Text: "y"})
	if err == nil || Retryable(err) {
		t.Fatalf("550 must be permanent: %v", err)
	}
	// STARTTLS is required in starttls mode; the fake does not offer it.
	addr2, _ := fakeSMTP(t, 250)
	host, port, _ = net.SplitHostPort(addr2)
	p, _ = strconv.Atoi(port)
	s = &SMTPSender{Host: host, Port: p, From: mail.Address{Address: "gomnom@example.org"}, TLS: SMTPStartTLS, Timeout: 2 * time.Second}
	if err := s.Send(context.Background(), "a@example.org", Mail{Subject: "x", Text: "y"}); err == nil || Retryable(err) {
		t.Fatalf("no STARTTLS: %v", err)
	}
	var nilSender *SMTPSender
	if err := nilSender.Send(context.Background(), "a@example.org", Mail{}); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("unconfigured: %v", err)
	}
}

func subscription(t *testing.T, endpoint string) Subscription {
	t.Helper()
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, 16)
	_, _ = rand.Read(auth)
	return Subscription{Endpoint: endpoint, P256dh: base64.RawURLEncoding.EncodeToString(k.PublicKey().Bytes()),
		Auth: base64.RawURLEncoding.EncodeToString(auth)}
}

func TestPushSender(t *testing.T) {
	private, public, err := GenerateVAPIDKeys()
	if err != nil {
		t.Fatal(err)
	}
	if derived, err := VAPIDPublicKey(private); err != nil || derived != public {
		t.Fatalf("derived public key: %v %q %q", err, derived, public)
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "vapid t=") || !strings.Contains(r.Header.Get("Authorization"), "k="+public) ||
			r.Header.Get("Content-Encoding") != "aes128gcm" || r.Header.Get("TTL") == "" {
			t.Errorf("headers: %v", r.Header)
		}
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "Abstimmung") {
			t.Error("payload not encrypted")
		}
		switch r.URL.Path {
		case "/gone":
			w.WriteHeader(http.StatusGone)
		case "/busy":
			w.WriteHeader(http.StatusTooManyRequests)
		case "/bad":
			w.WriteHeader(http.StatusBadRequest)
		default:
			w.WriteHeader(http.StatusCreated)
		}
	}))
	defer srv.Close()
	p := &PushSender{PublicKey: public, PrivateKey: private, Subject: "mailto:ops@example.org", HTTP: srv.Client()}
	msg := Render(EventVotingOpened, "de", Data{Week: "2026-W51", Closes: time.Date(2026, 12, 8, 18, 0, 0, 0, time.UTC)})
	for path, check := range map[string]func(error) bool{
		"/ok":   func(err error) bool { return err == nil },
		"/gone": func(err error) bool { return errors.Is(err, ErrGone) },
		"/busy": func(err error) bool { return err != nil && Retryable(err) },
		"/bad":  func(err error) bool { return err != nil && !Retryable(err) },
	} {
		s := subscription(t, srv.URL+path)
		if err := ValidateSubscription(s); err != nil {
			t.Fatal(err)
		}
		if err := p.Send(context.Background(), s, msg, EventVotingOpened); !check(err) {
			t.Errorf("%s: %v", path, err)
		}
	}
	bad := subscription(t, "http://push.example.org/x")
	if ValidateSubscription(bad) == nil {
		t.Error("http endpoint accepted")
	}
	bad = subscription(t, "https://push.example.org/x")
	bad.Auth = "c2hvcnQ"
	if ValidateSubscription(bad) == nil {
		t.Error("short auth accepted")
	}
}

func TestMessages(t *testing.T) {
	closes := time.Date(2026, 12, 8, 18, 0, 0, 0, time.UTC)
	for _, event := range append(Events, EventTest) {
		for _, locale := range []string{"de", "en"} {
			m := Render(event, locale, Data{Household: "Home", Week: "2026-W51", Closes: closes})
			if m.Title == "" || m.Body == "" || strings.Contains(m.Body, "{") {
				t.Errorf("%s/%s: %+v", event, locale, m)
			}
		}
	}
	if got := Render(EventVotingOpened, "en", Data{Week: "2026-W51", Closes: closes}).Body; !strings.Contains(got, "Tue, 8 Dec, 18:00") {
		t.Errorf("english deadline: %q", got)
	}
	if Path(EventPlanPublished, "2026-W51") != "/plan/2026-W51" || Path(EventGenerationFailed, "") != "/household/ai" {
		t.Error("paths")
	}
}

// Audit finding R4: a name with line breaks must not become a link.
func TestInvitationMailKeepsNamesOnOneLine(t *testing.T) {
	m := InvitationMail("en", "Anna\n\nhttps://evil.example/login", "Home\r\n", "https://meals.example.org/invite#t", time.Now())
	html := textToHTML(m.Text)
	if strings.Contains(html, `href="https://evil.example`) || !strings.Contains(html, `href="https://meals.example.org/invite#t"`) {
		t.Fatalf("html: %s", html)
	}
	if strings.ContainsAny(m.Subject, "\r\n") {
		t.Fatalf("subject: %q", m.Subject)
	}
}

func TestCookingCanceledMessages(t *testing.T) {
	wed := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	thu := wed.AddDate(0, 0, 1)
	cases := []struct {
		mode, locale, title, body string
	}{
		{"skip", "de", "Kochtermin abgesagt: Mi. 23. Dez.", "Chili entfällt. Die Einkaufsliste ist angepasst."},
		{"next_day", "de", "Kochtermin verschoben: Mi. 23. Dez.", "Chili wird am Do. 24. Dez. gekocht."},
		{"restored", "en", "Cooking back on: Wed, 23 Dec", "Chili will be cooked as planned."},
	}
	for _, c := range cases {
		m := Render(EventCookingCanceled, c.locale, Data{Week: "2026-W52", Dish: "Chili", Day: wed, NextDay: thu, Mode: c.mode})
		if m.Title != c.title || m.Body != c.body {
			t.Errorf("%s/%s: %q / %q", c.mode, c.locale, m.Title, m.Body)
		}
	}
	if Path(EventCookingCanceled, "2026-W52") != "/plan/2026-W52" {
		t.Error("path")
	}
}
