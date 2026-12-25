// Package imessage sends a picture through the Messages app of the Mac the
// server runs on, from the owner's account to the owner (D-084).
package imessage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var address = regexp.MustCompile(`^(\+[0-9]{8,15}|[^\s@"\\]+@[^\s@"\\]+\.[^\s@"\\]+)$`)

// Validate checks the phone number or Apple Account email to send to.
func Validate(to string) error {
	if to != "" && !address.MatchString(to) {
		return errors.New("IMESSAGE_TO must be a phone number like +16025550123 or an email address")
	}
	return nil
}

var (
	// ErrNotAllowed means that macOS does not let the server use Messages.
	ErrNotAllowed = errors.New("macOS does not let the app control Messages")
	// ErrUnknown means that the picture may have arrived or may still go out.
	ErrUnknown = errors.New("Messages did not say whether the picture arrived")
)

// Sender sends pictures to one address.
type Sender struct {
	to  string
	dir string
	// run is replaceable in tests.
	run func(ctx context.Context, script string, args ...string) (string, error)
}

// New returns a Sender to a valid address.
func New(to string) (*Sender, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	// Messages may not read files anywhere. Pictures works and needs no
	// further permission.
	return &Sender{to: to, dir: filepath.Join(home, "Pictures", "Gopher Capital"), run: osascript}, nil
}

// sendScript answers "<step> <detail>". Messages accepts a file before it is
// sent, so the script waits for the transfer, found by its unique file name.
// An error before "send" is certain not to have sent anything.
const sendScript = `on run argv
	set dest to item 1 of argv
	set pic to POSIX file (item 2 of argv)
	set picName to item 3 of argv
	try
		tell application "Messages"
			set acct to first account whose service type is iMessage and enabled is true
			set who to participant dest of acct
			get id of who
		end tell
	on error msg number n
		return "before " & n & " " & msg
	end try
	try
		tell application "Messages" to send pic to who
	on error msg number n
		return "send " & n & " " & msg
	end try
	repeat 60 times
		delay 1
		try
			tell application "Messages"
				repeat with t in (file transfers whose name is picName)
					if transfer status of t is finished then return "finished"
					if transfer status of t is failed then return "failed"
				end repeat
			end tell
		end try
	end repeat
	return "unknown"
end run`

// Send sends a PNG and waits until Messages has sent it. After any error but
// ErrUnknown the picture certainly did not arrive.
func (s *Sender) Send(ctx context.Context, name string, png []byte, now time.Time) error {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	// The file stays: Messages may show the picture from there.
	name = fmt.Sprintf("%s-%d.png", name, now.UnixMilli())
	path := filepath.Join(s.dir, name)
	if err := os.WriteFile(path, png, 0o600); err != nil {
		return err
	}
	// Time for the question whether the app may use Messages, and the transfer.
	ctx, cancel := context.WithTimeout(ctx, 6*time.Minute)
	defer cancel()
	out, err := s.run(ctx, sendScript, s.to, path, name)
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.Exited() || errors.Is(err, exec.ErrNotFound) { // the script catches its own errors, so it did not start
			return fmt.Errorf("osascript: %w", err)
		}
		return fmt.Errorf("%w: %w", ErrUnknown, err)
	}
	step, detail, _ := strings.Cut(strings.TrimSpace(out), " ")
	code, _, _ := strings.Cut(detail, " ")
	// The detail may name the address, so only its code goes on.
	switch {
	case step == "finished":
		return nil
	case step == "failed":
		return errors.New("Messages could not deliver the picture")
	case code == "-1743":
		return ErrNotAllowed
	case step == "before", code == "-1728": // -1728: no such address; other errors may come after sending
		return fmt.Errorf("Messages: error %s at step %q", code, step)
	}
	return ErrUnknown
}

func osascript(ctx context.Context, script string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "osascript", append([]string{"-e", script}, args...)...).Output()
	return string(out), err
}
