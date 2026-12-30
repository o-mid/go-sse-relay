package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/o-mid/go-sse-relay/internal/config"
)

func TestLoadDotEnvDoesNotOverrideExisting(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	if err := os.WriteFile(path, []byte("LISTEN_ADDR=127.0.0.1:18082\nINSTANCE_ID=from-file\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("INSTANCE_ID", "from-env")
	origListen, hadListen := os.LookupEnv("LISTEN_ADDR")
	if err := os.Unsetenv("LISTEN_ADDR"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if hadListen {
			_ = os.Setenv("LISTEN_ADDR", origListen)
			return
		}
		_ = os.Unsetenv("LISTEN_ADDR")
	})
	if err := config.LoadDotEnv(path); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("INSTANCE_ID"); got != "from-env" {
		t.Fatalf("INSTANCE_ID=%q", got)
	}
	if got := os.Getenv("LISTEN_ADDR"); got != "127.0.0.1:18082" {
		t.Fatalf("LISTEN_ADDR=%q", got)
	}
}

func TestValidateRequiresSecrets(t *testing.T) {
	cfg := config.Config{}
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected error when secrets are empty")
	}
	cfg.AllowInsecure = true
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	cfg = config.Config{HookSecret: "hook", StreamSecret: "stream"}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
}
