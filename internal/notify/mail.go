// SPDX-License-Identifier: MPL-2.0

package notify

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"strings"
	"time"
)

// TLS modes for SMTP.
const (
	SMTPStartTLS = "starttls" // port 587: plain connect, then STARTTLS (required)
	SMTPTLS      = "tls"      // port 465: TLS from the start
	SMTPNone     = "none"     // only for local test servers such as Mailpit
)

// Mail is a rendered e-mail.
type Mail struct {
	Subject string
	Text    string
	HTML    string // optional; built from Text when empty
}

// SMTPSender delivers e-mail through the operator's SMTP server.
type SMTPSender struct {
	Host     string
	Port     int
	Username string
	Password string
	From     mail.Address
	TLS      string
	Timeout  time.Duration // whole conversation, default 30 s
	// TLSConfig overrides certificate checks (tests only).
	TLSConfig *tls.Config
}

// MailFromMessage builds a mail from a notification text.
func MailFromMessage(m Message, footer string) Mail {
	text := m.Body
	if m.URL != "" {
		text += "\n\n" + m.URL
	}
	if footer != "" {
		text += "\n\n-- \n" + footer
	}
	return Mail{Subject: m.Title, Text: text}
}

// Send delivers one mail.
func (s *SMTPSender) Send(ctx context.Context, to string, m Mail) error {
	if s == nil || s.Host == "" {
		return ErrNotConfigured
	}
	rcpt, err := mail.ParseAddress(to)
	if err != nil {
		return permanent("invalid recipient: %v", err)
	}
	msg, err := s.compose(rcpt, m)
	if err != nil {
		return err
	}
	timeout := s.Timeout
	if timeout == 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	addr := net.JoinHostPort(s.Host, fmt.Sprint(s.Port))
	tlsConf := s.TLSConfig
	if tlsConf == nil {
		tlsConf = &tls.Config{ServerName: s.Host, MinVersion: tls.VersionTLS12}
	}
	var conn net.Conn
	d := &net.Dialer{}
	if s.TLS == SMTPTLS {
		conn, err = (&tls.Dialer{NetDialer: d, Config: tlsConf}).DialContext(ctx, "tcp", addr)
	} else {
		conn, err = d.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("smtp connect: %w", err)
	}
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	c, err := smtp.NewClient(conn, s.Host)
	if err != nil {
		conn.Close()
		return fmt.Errorf("smtp: %w", err)
	}
	defer c.Close()
	if s.TLS == SMTPStartTLS {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return permanent("smtp server does not offer STARTTLS")
		}
		if err := c.StartTLS(tlsConf); err != nil {
			return fmt.Errorf("smtp starttls: %w", err)
		}
	}
	if s.Username != "" {
		if err := c.Auth(smtp.PlainAuth("", s.Username, s.Password, s.Host)); err != nil {
			return smtpError("auth", err)
		}
	}
	if err := c.Mail(s.From.Address); err != nil {
		return smtpError("mail from", err)
	}
	if err := c.Rcpt(rcpt.Address); err != nil {
		return smtpError("rcpt to", err)
	}
	w, err := c.Data()
	if err != nil {
		return smtpError("data", err)
	}
	if _, err := w.Write(msg); err != nil {
		return fmt.Errorf("smtp data: %w", err)
	}
	if err := w.Close(); err != nil {
		return smtpError("data", err)
	}
	return c.Quit()
}

// smtpError makes 5xx answers permanent; 4xx and network errors retry.
func smtpError(step string, err error) error {
	var te *textproto.Error
	if errors.As(err, &te) && te.Code >= 500 {
		return permanent("smtp %s: %v", step, err)
	}
	return fmt.Errorf("smtp %s: %w", step, err)
}

func (s *SMTPSender) compose(to *mail.Address, m Mail) ([]byte, error) {
	var buf bytes.Buffer
	id := make([]byte, 12)
	_, _ = rand.Read(id)
	domain := "localhost"
	if at := strings.LastIndexByte(s.From.Address, '@'); at >= 0 {
		domain = s.From.Address[at+1:]
	}
	mw := multipart.NewWriter(&buf)
	headers := []string{
		"From: " + s.From.String(),
		"To: " + to.String(),
		"Subject: " + mime.QEncoding.Encode("utf-8", strings.ReplaceAll(m.Subject, "\n", " ")),
		"Date: " + time.Now().Format(time.RFC1123Z),
		"Message-ID: <" + hex.EncodeToString(id) + "@" + domain + ">",
		"MIME-Version: 1.0",
		"Auto-Submitted: auto-generated",
		`Content-Type: multipart/alternative; boundary="` + mw.Boundary() + `"`,
	}
	var head bytes.Buffer
	for _, h := range headers {
		head.WriteString(h + "\r\n")
	}
	head.WriteString("\r\n")
	htmlBody := m.HTML
	if htmlBody == "" {
		htmlBody = textToHTML(m.Text)
	}
	for _, part := range []struct{ ctype, body string }{{"text/plain", m.Text}, {"text/html", htmlBody}} {
		pw, err := mw.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {part.ctype + "; charset=utf-8"},
			"Content-Transfer-Encoding": {"quoted-printable"},
		})
		if err != nil {
			return nil, err
		}
		qp := quotedprintable.NewWriter(pw)
		if _, err := qp.Write([]byte(strings.ReplaceAll(part.body, "\n", "\r\n"))); err != nil {
			return nil, err
		}
		if err := qp.Close(); err != nil {
			return nil, err
		}
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}
	return append(head.Bytes(), buf.Bytes()...), nil
}

// textToHTML renders plain text as simple HTML without external
// resources: escaped paragraphs, links for lines that are URLs.
func textToHTML(text string) string {
	var b strings.Builder
	b.WriteString(`<!doctype html><html><body style="font-family:sans-serif;line-height:1.5">`)
	for _, para := range strings.Split(text, "\n\n") {
		para = strings.TrimSpace(para)
		if para == "" {
			continue
		}
		if strings.HasPrefix(para, "https://") || strings.HasPrefix(para, "http://") {
			u := html.EscapeString(para)
			fmt.Fprintf(&b, `<p><a href="%s">%s</a></p>`, u, u)
			continue
		}
		if strings.HasPrefix(para, "-- \n") {
			fmt.Fprintf(&b, `<p style="color:#666;font-size:0.9em">%s</p>`, html.EscapeString(strings.TrimPrefix(para, "-- \n")))
			continue
		}
		fmt.Fprintf(&b, "<p>%s</p>", strings.ReplaceAll(html.EscapeString(para), "\n", "<br>"))
	}
	b.WriteString("</body></html>")
	return b.String()
}
