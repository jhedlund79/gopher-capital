// Command killswitch engages, releases or shows the global kill switch by
// writing directly to the database (DATABASE_PATH from .env). It works
// whether or not the server is running: a running server reads the switch
// from the database before every entry, and a restarted one keeps it.
// It cannot flatten positions (that needs the running server: use
// scripts/killswitch.sh, which tries the API first). It places no orders.
// Run from the repository root: make kill-switch REASON="..."
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/config"
	"github.com/jhedlund79/gopher-capital/backend/internal/safeguards"
	"github.com/jhedlund79/gopher-capital/backend/internal/storage"
)

func main() {
	envFile := flag.String("env-file", ".env", "optional .env file")
	reason := flag.String("reason", "engaged from the terminal", "why (engage only)")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: killswitch [-reason TEXT] engage|release|status")
	}
	flag.Parse()
	if flag.NArg() != 1 {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(context.Background(), os.Stdout, *envFile, flag.Arg(0), *reason); err != nil {
		fmt.Fprintln(os.Stderr, "FAILED:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, w io.Writer, envFile, action, reason string) error {
	cfg, err := config.Load(envFile)
	if err != nil {
		return err
	}
	db, err := storage.Open(ctx, cfg.DatabasePath)
	if err != nil {
		return err
	}
	defer db.Close()
	st := db.Insights()
	now := time.Now().UTC()
	var k safeguards.KillSwitch
	switch action {
	case "engage":
		k = safeguards.KillSwitch{Engaged: true, Reason: reason, Source: "cli", At: &now}
	case "release":
		kv, err := st.Settings(ctx)
		if err != nil {
			return err
		}
		var prev safeguards.KillSwitch
		_ = json.Unmarshal([]byte(kv[safeguards.KeyKillSwitch]), &prev)
		k = safeguards.KillSwitch{Engaged: false, Source: "cli", At: &now}
		if prev.Engaged {
			if err := st.PutSettings(ctx, map[string]string{safeguards.KeyKillTested: now.Format(time.RFC3339)}, now); err != nil {
				return err
			}
		}
	case "status":
		kv, err := st.Settings(ctx)
		if err != nil {
			return err
		}
		raw := kv[safeguards.KeyKillSwitch]
		if raw == "" {
			raw = `{"engaged":false}`
		}
		_, err = fmt.Fprintln(w, raw)
		return err
	default:
		return errors.New("action must be engage, release or status")
	}
	b, _ := json.Marshal(k)
	if err := st.PutSettings(ctx, map[string]string{safeguards.KeyKillSwitch: string(b)}, now); err != nil {
		return err
	}
	_, err = fmt.Fprintln(w, string(b))
	return err
}
