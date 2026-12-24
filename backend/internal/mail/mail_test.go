package mail

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	netmail "net/mail"
	"strings"
	"testing"
	"time"
)

// server is a small SMTP server; it returns the messages it took.
func server(t *testing.T, password string) (*Sender, chan string) {
	t.Helper()
	h := httptest.NewTLSServer(nil) // for its certificate
	t.Cleanup(h.Close)
	l, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: h.TLS.Certificates})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	got := make(chan string, 1)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			serve(c, password, got)
		}
	}()
	s := New(Config{Server: l.Addr().String(), User: "me@example.com", Password: "app-pass", To: "inbox@example.com"})
	s.tls = h.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	s.tls.ServerName = "127.0.0.1"
	return s, got
}

func serve(c net.Conn, password string, got chan string) {
	defer c.Close()
	r := bufio.NewReader(c)
	say := func(s string) { _, _ = io.WriteString(c, s+"\r\n") }
	say("220 test")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		switch f := strings.Fields(line); strings.ToUpper(f[0]) {
		case "EHLO":
			say("250-test")
			say("250 AUTH PLAIN")
		case "AUTH":
			b, _ := base64.StdEncoding.DecodeString(f[2])
			if string(b) != "\x00me@example.com\x00"+password {
				say("535 5.7.8 Username and Password not accepted")
				continue
			}
			say("235 ok")
		case "DATA":
			say("354 go")
			var b strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				b.WriteString(strings.TrimPrefix(l, "."))
			}
			got <- b.String()
			say("250 ok")
		case "QUIT":
			say("221 bye")
			return
		default:
			say("250 ok")
		}
	}
}

func TestSend(t *testing.T) {
	s, got := server(t, "app-pass")
	pic := bytes.Repeat([]byte{0, 1, 2, 250}, 1000)
	text := "Zürich <1>: +1.0% today\n.\nVirtual money."
	if err := s.Send(context.Background(), Message{ID: "daily-summary-2026-12-24", Subject: "Daily summary\r\nBcc: x@example.com", Text: text, PNG: pic}, time.Now()); err != nil {
		t.Fatal(err)
	}
	m, err := netmail.ReadMessage(strings.NewReader(<-got))
	if err != nil {
		t.Fatal(err)
	}
	if m.Header.Get("Bcc") != "" || m.Header.Get("Message-Id") != "<daily-summary-2026-12-24@example.com>" || m.Header.Get("To") != "inbox@example.com" {
		t.Errorf("headers %v", m.Header)
	}
	_, p, _ := mime.ParseMediaType(m.Header.Get("Content-Type"))
	rel := multipart.NewReader(m.Body, p["boundary"])
	alt, err := rel.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	_, p, _ = mime.ParseMediaType(alt.Header.Get("Content-Type"))
	ar := multipart.NewReader(alt, p["boundary"])
	plain, _ := ar.NextPart()
	if b, _ := io.ReadAll(plain); strings.ReplaceAll(string(b), "\r\n", "\n") != text {
		t.Errorf("text %q", b)
	}
	page, _ := ar.NextPart()
	if b, _ := io.ReadAll(page); !strings.Contains(string(b), `src="cid:card"`) || !strings.Contains(string(b), "&lt;1&gt;") {
		t.Errorf("page %q", b)
	}
	img, err := rel.NextPart()
	if err != nil || img.Header.Get("Content-Id") != "<card>" {
		t.Fatalf("picture: %v", err)
	}
	if b, _ := io.ReadAll(base64.NewDecoder(base64.StdEncoding, img)); !bytes.Equal(b, pic) {
		t.Errorf("picture changed: %d bytes", len(b))
	}
}

func TestRefusedAndUnreachable(t *testing.T) {
	s, _ := server(t, "another")
	err := s.Send(context.Background(), Message{ID: "x", Text: "x"}, time.Now())
	if !Refused(err) || strings.Contains(err.Error(), "app-pass") {
		t.Errorf("wrong password: %v", err)
	}
	s.c.Server = "127.0.0.1:1"
	if err := s.Send(context.Background(), Message{ID: "x", Text: "x"}, time.Now()); err == nil || Refused(err) {
		t.Errorf("unreachable: %v", err)
	}
}

func TestValidate(t *testing.T) {
	ok := Config{Server: "smtp.gmail.com:465", User: "a@b.com", Password: "p", To: "c@d.com"}
	if err := ok.Validate(); err != nil || !ok.On() {
		t.Error(err)
	}
	if err := (Config{Server: "smtp.gmail.com:465"}).Validate(); err != nil {
		t.Error(err)
	}
	for _, c := range []Config{{Server: "x:1", User: "a@b.com"}, {Server: "x", User: "a@b.com", Password: "p", To: "c@d.com"},
		{Server: "x:1", User: "a@b.com", Password: "p", To: "c@d.com\r\nBcc: e@f.com"}} {
		if c.Validate() == nil {
			t.Errorf("accepted %+v", c)
		}
	}
}
