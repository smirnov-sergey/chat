//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestCommandFailureLogging(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()

	dir := t.TempDir()
	const dotenv = "POSTGRES_PASSWORD=\"test-secret\n"
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(dotenv), 0600); err != nil {
		t.Fatal(err)
	}

	build := exec.CommandContext(ctx, "go", "build", "-o", dir, "./cmd/chat", "./cmd/migrate")
	build.Dir = filepath.Join("..", "..")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build commands: %v\n%s", err, output)
	}

	for _, tt := range []struct {
		name    string
		args    []string
		message string
	}{
		{name: "chat", message: "Chat failed"},
		{name: "migrate", args: []string{"up"}, message: "migration command failed"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			binary := filepath.Join(dir, tt.name)
			if runtime.GOOS == "windows" {
				binary += ".exe"
			}
			command := exec.CommandContext(ctx, binary, tt.args...)
			command.Dir = dir
			_, err := command.Output()
			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
				t.Fatalf("command error = %v, want exit code 1", err)
			}

			var entry struct {
				Level   string `json:"level"`
				Message string `json:"msg"`
				Error   string `json:"error"`
			}
			if err := json.Unmarshal(exitErr.Stderr, &entry); err != nil {
				t.Fatalf("decode command log: %v", err)
			}
			if entry.Level != "ERROR" || entry.Message != tt.message || entry.Error != "load .env: invalid syntax" ||
				bytes.Contains(exitErr.Stderr, []byte("test-secret")) {
				t.Fatal("expected a JSON error record without the value from .env")
			}
		})
	}
}
