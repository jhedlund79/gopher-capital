package imessage

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestValidate(t *testing.T) {
	for to, ok := range map[string]bool{"": true, "+16025550123": true, "me@example.com": true,
		"6025550123": false, "me": false, "+1602 555 0123": false, "a@b.c\nx": false} {
		if (Validate(to) == nil) != ok {
			t.Errorf("%q: want ok %v", to, ok)
		}
	}
}

func TestSend(t *testing.T) {
	other := errors.New("other")
	for _, c := range []struct {
		out  string
		err  error
		want error // nil: sent, other: certainly not sent
	}{
		{"finished\n", nil, nil},
		{"failed\n", nil, other},
		{"unknown\n", nil, ErrUnknown},
		{"", nil, ErrUnknown},
		{"before -1743 Not authorized to send Apple events to Messages.\n", nil, ErrNotAllowed},
		{"before -1712 AppleEvent timed out.\n", nil, other},
		{"send -1712 AppleEvent timed out.\n", nil, ErrUnknown},
		{"send -1728 Can't get participant.\n", nil, other},
		{"send -609 Connection is invalid.\n", nil, ErrUnknown},
		{"", context.DeadlineExceeded, ErrUnknown},
		{"", exec.ErrNotFound, other},
	} {
		s := &Sender{to: "me@example.com", dir: filepath.Join(t.TempDir(), "a", "b")}
		s.run = func(_ context.Context, _ string, args ...string) (string, error) {
			b, err := os.ReadFile(args[1])
			if err != nil || string(b) != "png" || args[0] != "me@example.com" || args[2] != filepath.Base(args[1]) {
				t.Errorf("args %q, picture %q, %v", args, b, err)
			}
			return c.out, c.err
		}
		err := s.Send(context.Background(), "summary", []byte("png"), time.Now())
		known := errors.Is(err, ErrUnknown) || errors.Is(err, ErrNotAllowed)
		if c.want == other && (err == nil || known) || c.want != other && !errors.Is(err, c.want) {
			t.Errorf("%q %v: got %v, want %v", c.out, c.err, err, c.want)
		}
	}
}

// TestReal sends a picture for real:
// IMESSAGE_TEST_TO=... IMESSAGE_TEST_PNG=card.png go test -run Real -v ./internal/imessage
func TestReal(t *testing.T) {
	to := os.Getenv("IMESSAGE_TEST_TO")
	if runtime.GOOS != "darwin" || to == "" {
		t.Skip("needs a Mac and IMESSAGE_TEST_TO")
	}
	if err := Validate(to); err != nil {
		t.Fatal(err)
	}
	png, err := os.ReadFile(os.Getenv("IMESSAGE_TEST_PNG"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(to)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Send(context.Background(), "test", png, time.Now()); err != nil {
		t.Fatal(err)
	}
}
