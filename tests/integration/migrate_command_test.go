//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestMigrateCommandApplyAndRepeat(t *testing.T) {
	db := integrationDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	var schema string
	if err := db.QueryRowContext(ctx, "SELECT current_schema()").Scan(&schema); err != nil {
		t.Fatal(err)
	}
	settings := testPostgresConfig(t)
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot resolve project directory")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(source), "..", ".."))
	migrations, err := filepath.Glob(filepath.Join(root, "migrations", "*.sql"))
	if err != nil || len(migrations) == 0 {
		t.Fatalf("cannot find SQL migrations: %v", err)
	}
	binary := filepath.Join(t.TempDir(), "migrate")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	build := exec.CommandContext(ctx, "go", "build", "-o", binary, "./cmd/migrate")
	build.Dir = root
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build migration command: %v\n%s", err, output)
	}

	for _, expectedApplied := range []int{len(migrations), 0} {
		command := exec.CommandContext(ctx, binary, "up")
		command.Dir = root
		// Explicit settings override the local .env and keep both runs in the test schema.
		command.Env = append(command.Environ(),
			"POSTGRES_HOST="+settings.Host,
			"POSTGRES_PORT="+settings.Port,
			"POSTGRES_DB="+settings.Database,
			"POSTGRES_USER="+settings.User,
			"POSTGRES_PASSWORD="+settings.Password,
			"POSTGRES_SSLMODE="+settings.SSLMode,
			"SESSION_COOKIE_SECURE=false",
			"STORAGE_DIR=storage/files",
			"MAX_PHOTO_SIZE=5242880",
			"PGOPTIONS=-c search_path="+schema,
		)
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("migration command: %v\n%s", err, output)
		}
		// Goose writes progress before the final application log.
		lines := bytes.Split(bytes.TrimSpace(output), []byte("\n"))
		var entry struct {
			Level   string `json:"level"`
			Message string `json:"msg"`
			Applied *int   `json:"applied"`
		}
		if err := json.Unmarshal(lines[len(lines)-1], &entry); err != nil {
			t.Fatalf("decode migration log: %v, output=%q", err, output)
		}
		if entry.Level != "INFO" || entry.Message != "migrations complete" || entry.Applied == nil || *entry.Applied != expectedApplied {
			t.Fatalf("migration log = %q, want INFO migrations complete with applied=%d", output, expectedApplied)
		}
		var applied, users, sessions int
		if err := db.QueryRowContext(ctx, `
			SELECT
				(SELECT count(*) FROM goose_db_version WHERE version_id > 0 AND is_applied),
				(SELECT count(*) FROM users),
				(SELECT count(*) FROM sessions)
		`).Scan(&applied, &users, &sessions); err != nil {
			t.Fatal(err)
		}
		if applied != len(migrations) || users != 0 || sessions != 0 {
			t.Fatalf("applied=%d, users=%d, sessions=%d; want %d, 0, 0", applied, users, sessions, len(migrations))
		}
	}
}
