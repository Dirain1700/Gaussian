package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

func clearDatabaseEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{"DATABASE_URL", "POSTGRES_DB", "POSTGRES_USER", "POSTGRES_PASSWORD", "POSTGRES_HOST", "POSTGRES_PORT", "POSTGRES_SSLMODE"} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDatabaseEnvFile(t *testing.T) {
	clearDatabaseEnv(t)
	file := filepath.Join(t.TempDir(), "settings.env")
	text := "POSTGRES_DB='test /#日本語'\nPOSTGRES_USER='u@ser'\nPOSTGRES_PASSWORD='a@:/#$word'\nPOSTGRES_HOST=::1\nPOSTGRES_PORT=55432\n"
	if err := os.WriteFile(file, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	dsn, err := DatabaseURL(file)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal("constructed URL cannot be parsed")
	}
	if cfg.Database != "test /#日本語" || cfg.User != "u@ser" || cfg.Password != "a@:/#$word" || cfg.Host != "::1" || cfg.Port != 55432 || cfg.TLSConfig != nil {
		t.Fatal("connection fields did not round-trip")
	}
	if _, exists := os.LookupEnv("POSTGRES_PASSWORD"); exists {
		t.Fatal("env file modified process environment")
	}
	t.Setenv("POSTGRES_PORT", "5433")
	dsn, err = DatabaseURL(file)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err = pgx.ParseConfig(dsn)
	if err != nil || cfg.Port != 5433 {
		t.Fatal("process environment must override file")
	}
	t.Setenv("DATABASE_URL", "postgresql://explicit/db")
	dsn, err = DatabaseURL(file)
	if err != nil || dsn != "postgresql://explicit/db" {
		t.Fatal("explicit URL was not preserved")
	}
	t.Setenv("DATABASE_URL", "")
	t.Setenv("POSTGRES_PASSWORD", "")
	if _, err := DatabaseURL(file); err == nil {
		t.Fatal("empty environment password must not fall back to file")
	}
}

func TestDatabaseDefaultsAndErrors(t *testing.T) {
	t.Chdir(t.TempDir())
	clearDatabaseEnv(t)
	t.Setenv("POSTGRES_PASSWORD", "test")
	dsn, err := DatabaseURL(".env")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil || cfg.Database != "gaussian" || cfg.User != "gaussian" || cfg.Host != "127.0.0.1" || cfg.Port != 5432 {
		t.Fatal("unexpected defaults")
	}
	for _, port := range []string{"0", "65536", "not-a-port"} {
		t.Setenv("POSTGRES_PORT", port)
		if _, err := DatabaseURL(""); err == nil {
			t.Fatal("invalid port accepted")
		}
	}
	if _, err := DatabaseURL(filepath.Join(t.TempDir(), "missing.env")); err == nil {
		t.Fatal("explicit missing file accepted")
	}
	file := filepath.Join(t.TempDir(), "invalid.env")
	secret := "do-not-print-this-secret"
	if err := os.WriteFile(file, []byte("POSTGRES_PASSWORD='"+secret), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := DatabaseURL(file); err == nil || strings.Contains(err.Error(), secret) {
		t.Fatal("parse error must not expose source contents")
	}
}
