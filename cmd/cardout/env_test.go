package main

import (
	"os"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
)

func TestLoadDotEnv(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile(".env", []byte("CARDOUT_SECRET=from-dotenv\nCARDOUT_OWNER=dotenv@example.com\nCARDOUT_URL=https://evil.example\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{secretEnv, cloneServerEnv} {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
	t.Setenv(ownerEnv, "env@example.com")
	loadDotEnv(".env")
	if got := os.Getenv(secretEnv); got != "from-dotenv" {
		t.Errorf("%s = %q, want it from .env", secretEnv, got)
	}
	if got := os.Getenv(ownerEnv); got != "env@example.com" {
		t.Errorf("%s = %q, want the environment to win over .env", ownerEnv, got)
	}
	if got, set := os.LookupEnv(cloneServerEnv); set {
		t.Errorf("%s = %q, want it never read from .env", cloneServerEnv, got)
	}
	loadDotEnv("missing.env")
}
