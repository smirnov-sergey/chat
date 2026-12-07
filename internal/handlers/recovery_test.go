package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"chat/internal/logger"
)

func TestRecoveryMiddleware(t *testing.T) {
	const privateValue = "private panic details"
	for _, tt := range []struct {
		name        string
		panicValue  any
		startedBody string
		wantStatus  int
		wantAbort   bool
		wantLog     bool
	}{
		{"before response", privateValue, "", http.StatusInternalServerError, false, true},
		{"after response started", privateValue, "partial response", http.StatusOK, true, true},
		{"intentional abort", http.ErrAbortHandler, "", http.StatusOK, true, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var output bytes.Buffer
			l := logger.New(&output)
			next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tt.startedBody != "" {
					w.Write([]byte(tt.startedBody))
				}
				panic(tt.panicValue)
			})
			handler := RequestIDMiddleware()(LoggingMiddleware(l)(RecoveryMiddleware(l)(next)))
			rec := httptest.NewRecorder()

			var recovered any
			func() {
				defer func() { recovered = recover() }()
				handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
			}()

			if (tt.wantAbort && recovered != http.ErrAbortHandler) || (!tt.wantAbort && recovered != nil) {
				t.Fatalf("unexpected panic propagated: %T", recovered)
			}
			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			if strings.Contains(rec.Body.String(), privateValue) || strings.Contains(output.String(), privateValue) {
				t.Fatal("panic value leaked")
			}
			if tt.startedBody != "" && rec.Body.String() != tt.startedBody {
				t.Fatalf("partial response was modified: %q", rec.Body.String())
			}
			if !tt.wantLog {
				if output.Len() != 0 {
					t.Fatal("intentional abort produced a log")
				}
				return
			}

			decoder := json.NewDecoder(&output)
			var entry struct {
				Level     string `json:"level"`
				Message   string `json:"msg"`
				RequestID string `json:"request_id"`
				Stack     string `json:"stack"`
			}
			if err := decoder.Decode(&entry); err != nil {
				t.Fatalf("decode panic log: %v", err)
			}
			requestID := rec.Header().Get("X-Request-ID")
			if requestID == "" || entry.RequestID != requestID || entry.Level != "ERROR" ||
				entry.Message != "HTTP handler panic" || entry.Stack == "" {
				t.Fatalf("unexpected panic log: %+v", entry)
			}
			if !tt.wantAbort {
				if !strings.Contains(rec.Body.String(), "internal server error") {
					t.Fatalf("unexpected error response: %q", rec.Body.String())
				}
				var requestLog struct {
					RequestID string `json:"request_id"`
					Status    int    `json:"status"`
				}
				if err := decoder.Decode(&requestLog); err != nil {
					t.Fatalf("decode request log: %v", err)
				}
				if requestLog.RequestID != requestID || requestLog.Status != http.StatusInternalServerError {
					t.Fatalf("unexpected request log: %+v", requestLog)
				}
			}
		})
	}
}
