package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEngageReleaseStatus(t *testing.T) {
	dir := t.TempDir()
	env := filepath.Join(dir, ".env")
	if err := os.WriteFile(env, []byte("DATABASE_PATH="+filepath.Join(dir, "k.db")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	var out bytes.Buffer
	for _, step := range []struct{ action, want string }{
		{"status", `"engaged":false`}, {"engage", `"engaged":true`}, {"status", `"reason":"drill"`}, {"release", `"engaged":false`},
	} {
		out.Reset()
		if err := run(ctx, &out, env, step.action, "drill"); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), step.want) {
			t.Fatalf("%s: %s", step.action, out.String())
		}
	}
	if err := run(ctx, &out, env, "explode", ""); err == nil {
		t.Fatal("bad action accepted")
	}
}
