// Package mail sends the daily summary by email from the owner's own mail
// account to an address of theirs (D-083). Pictures in an inbox stay, unlike
// those of the push service.
package mail

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	netmail "net/mail"
	"net/smtp"
	"net/textproto"
	"strings"
	"time"
)

// Config is the account to send with. Password is an app password, never the
// account's own.
type Config struct {
	Server   string // host:port, TLS from the start (port 465)
	User     string // the account, also the sender
	Password string
	To       string
}

// On reports whether email is set up.
func (c Config) On() bool { return c.User != "" && c.Password != "" && c.To != "" }

// Validate checks a configuration that has any part filled in.
func (c Config) Validate() error {
	if c.User == "" && c.Password == "" && c.To == "" {
		return nil
	}
	if !c.On() {
		return errors.New("EMAIL_USER, EMAIL_APP_PASSWORD and EMAIL_TO go together")
	}
	if _, _, err := net.SplitHostPort(c.Server); err != nil {
		return fmt.Errorf("EMAIL_SERVER must be host:port: %w", err)
	}
	for _, a := range []string{c.User, c.To} {
		if p, err := netmail.ParseAddress(a); err != nil || p.Address != a {
			return errors.New("EMAIL_USER and EMAIL_TO must be plain email addresses")
		}
	}
	return nil
}

// Message is one email. ID makes sending it again harmless: the same ID gives
// the same Message-ID, by which Gmail keeps one copy.
type Message struct {
	ID, Subject, Text string
	PNG               []byte // shown in the email, optional
}

// Refused tells whether the server turned the message or the sign-in down for
// good, so that trying again does not help.
func Refused(err error) bool {
	var p *textproto.Error
	return errors.As(err, &p) && p.Code >= 500
}

// Sender sends messages.
type Sender struct {
	c    Config
	tls  *tls.Config // replaceable in tests
	wait time.Duration
}

// New builds a Sender.
func New(c Config) *Sender {
	host, _, _ := net.SplitHostPort(c.Server)
	return &Sender{c: c, tls: &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}, wait: 30 * time.Second}
}

// Send delivers m. Errors never contain the password.
func (s *Sender) Send(ctx context.Context, m Message, now time.Time) error {
	body, err := s.compose(m, now)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, s.wait)
	defer cancel()
	conn, err := (&tls.Dialer{Config: s.tls}).DialContext(ctx, "tcp", s.c.Server)
	if err != nil {
		return fmt.Errorf("connect to the mail server: %w", err)
	}
	defer conn.Close()
	if d, ok := ctx.Deadline(); ok {
		if err := conn.SetDeadline(d); err != nil {
			return err
		}
	}
	c, err := smtp.NewClient(conn, s.tls.ServerName)
	if err != nil {
		return fmt.Errorf("mail server: %w", err)
	}
	if err := c.Auth(smtp.PlainAuth("", s.c.User, s.c.Password, s.tls.ServerName)); err != nil {
		return fmt.Errorf("sign in to the mail server: %w", err)
	}
	if err := c.Mail(s.c.User); err != nil {
		return fmt.Errorf("mail sender: %w", err)
	}
	if err := c.Rcpt(s.c.To); err != nil {
		return fmt.Errorf("mail recipient: %w", err)
	}
	w, err := c.Data()
	if err != nil {
		return fmt.Errorf("mail text: %w", err)
	}
	if _, err := w.Write(body); err != nil {
		return fmt.Errorf("mail text: %w", err)
	}
	if err := w.Close(); err != nil { // the server's yes
		return fmt.Errorf("mail text: %w", err)
	}
	_ = c.Quit() // delivered already
	return nil
}

const crlf = "\r\n"

func (s *Sender) compose(m Message, now time.Time) ([]byte, error) {
	var b bytes.Buffer
	rel := multipart.NewWriter(&b)
	_, domain, _ := strings.Cut(s.c.User, "@")
	for _, h := range [][2]string{
		{"From", (&netmail.Address{Name: "Gopher Capital", Address: s.c.User}).String()},
		{"To", s.c.To},
		{"Subject", mime.QEncoding.Encode("utf-8", oneLine(m.Subject))},
		{"Date", now.Format(time.RFC1123Z)},
		{"Message-ID", "<" + m.ID + "@" + domain + ">"},
		{"MIME-Version", "1.0"},
		{"Content-Type", `multipart/related; type="multipart/alternative"; boundary="` + rel.Boundary() + `"`},
	} {
		b.WriteString(h[0] + ": " + h[1] + crlf)
	}
	b.WriteString(crlf)

	var alt bytes.Buffer
	aw := multipart.NewWriter(&alt)
	page := `<p style="font-family:sans-serif;white-space:pre-line">` + html.EscapeString(m.Text) + `</p>`
	if len(m.PNG) > 0 {
		page = `<img src="cid:card" width="400" style="display:block;width:100%;max-width:400px;height:auto" alt="` + html.EscapeString(m.Text) + `">`
	}
	for _, p := range [][2]string{{"text/plain", m.Text}, {"text/html", page}} {
		w, err := aw.CreatePart(textproto.MIMEHeader{"Content-Type": {p[0] + "; charset=utf-8"}, "Content-Transfer-Encoding": {"quoted-printable"}})
		if err != nil {
			return nil, err
		}
		q := quotedprintable.NewWriter(w)
		if _, err := q.Write([]byte(p[1])); err != nil {
			return nil, err
		}
		if err := q.Close(); err != nil {
			return nil, err
		}
	}
	if err := aw.Close(); err != nil {
		return nil, err
	}
	w, err := rel.CreatePart(textproto.MIMEHeader{"Content-Type": {`multipart/alternative; boundary="` + aw.Boundary() + `"`}})
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(alt.Bytes()); err != nil {
		return nil, err
	}
	if len(m.PNG) > 0 {
		w, err := rel.CreatePart(textproto.MIMEHeader{"Content-Type": {"image/png"}, "Content-Transfer-Encoding": {"base64"},
			"Content-ID": {"<card>"}, "Content-Disposition": {`inline; filename="summary.png"`}})
		if err != nil {
			return nil, err
		}
		for x := base64.StdEncoding.EncodeToString(m.PNG); x != ""; {
			n := min(76, len(x))
			if _, err := w.Write([]byte(x[:n] + crlf)); err != nil {
				return nil, err
			}
			x = x[n:]
		}
	}
	if err := rel.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
