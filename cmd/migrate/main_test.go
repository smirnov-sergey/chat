package main

import (
	"os"
	"strings"
	"testing"
)

func TestRunRejectsInvalidArguments(t *testing.T) {
	for _, args := range [][]string{nil, {"down"}, {"up", "extra"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			err := run(args)
			if err == nil || !strings.HasPrefix(err.Error(), "usage:") {
				t.Fatalf("run error = %v, want usage error", err)
			}
		})
	}
}

func TestRunRejectsMalformedDotEnv(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile(".env", []byte("POSTGRES_PASSWORD=\"test-secret\n"), 0600); err != nil {
		t.Fatal(err)
	}
	err := run([]string{"up"})
	if err == nil || err.Error() != "load .env: invalid syntax" {
		t.Fatal("want a .env syntax error without the value from the file")
	}
}

func TestRunRejectsMissingPostgresConfiguration(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("STORAGE_DIR", "storage/files")
	t.Setenv("MAX_PHOTO_SIZE", "5242880")
	t.Setenv("POSTGRES_HOST", "")
	err := run([]string{"up"})
	if err == nil || !strings.Contains(err.Error(), "POSTGRES_HOST") {
		t.Fatalf("run error = %v, want missing PostgreSQL host", err)
	}
}
