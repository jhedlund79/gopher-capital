package live

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// Keychain account names under the service (LIVE_KEYCHAIN_SERVICE).
const (
	AccountKeyID  = "key_id"
	AccountSecret = "secret"
)

// Keys are the live Alpaca API keys. They never leave the process: not to
// the database, the logs, the dashboard or the AI.
type Keys struct {
	KeyID, Secret string
}

// Runner runs a command and returns its standard output (replaceable in
// tests).
type Runner func(ctx context.Context, name string, args ...string) ([]byte, error)

// SecurityPath is macOS's Keychain command-line tool.
const SecurityPath = "/usr/bin/security"

func execRunner(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).Output()
}

// KeychainKeys reads the live key id and secret from the login Keychain:
//
//	security find-generic-password -s <service> -a key_id -w
//	security find-generic-password -s <service> -a secret -w
//
// run may be nil (the real security tool).
func KeychainKeys(ctx context.Context, service string, run Runner) (Keys, error) {
	if service == "" {
		return Keys{}, errors.New("live: keychain service is empty")
	}
	if run == nil {
		run = execRunner
	}
	read := func(account string) (string, error) {
		out, err := run(ctx, SecurityPath, "find-generic-password", "-s", service, "-a", account, "-w")
		if err != nil {
			// Never include the command output: it could hold the secret.
			return "", fmt.Errorf("live: no Keychain item %q / %q (add it with `make live-keys`): %v", service, account, err)
		}
		v := strings.TrimSpace(string(out))
		if v == "" {
			return "", fmt.Errorf("live: Keychain item %q / %q is empty", service, account)
		}
		return v, nil
	}
	id, err := read(AccountKeyID)
	if err != nil {
		return Keys{}, err
	}
	secret, err := read(AccountSecret)
	if err != nil {
		return Keys{}, err
	}
	if strings.HasPrefix(id, "PK") {
		// Alpaca paper key ids start with PK; live ones with AK.
		return Keys{}, fmt.Errorf("live: the Keychain key id under %q looks like a paper key (PK...); store the live key (AK...)", service)
	}
	return Keys{KeyID: id, Secret: secret}, nil
}
