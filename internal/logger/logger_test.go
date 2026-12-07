package logger_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"testing"

	"chat/internal/logger"
)

func TestNewWithLevelFiltersLogs(t *testing.T) {
	var output bytes.Buffer
	l := logger.NewWithLevel(&output, slog.LevelWarn)
	l.Info("request")
	if output.Len() != 0 {
		t.Fatal("INFO should be filtered at WARN")
	}

	l.Warn("cleanup failed")
	l.Error("server failed")
	decoder := json.NewDecoder(&output)
	for _, want := range []string{"WARN", "ERROR"} {
		var entry struct {
			Level string `json:"level"`
		}
		if err := decoder.Decode(&entry); err != nil {
			t.Fatalf("decode %s log: %v", want, err)
		}
		if entry.Level != want {
			t.Fatalf("level = %q, want %q", entry.Level, want)
		}
	}
}
