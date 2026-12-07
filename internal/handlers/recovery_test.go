package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"chat/internal/logger"
	"chat/internal/model/session"
)

func TestRecoveryMiddleware(t *testing.T) {
	const privateValue = "private panic details"
	const route = "/conversations/{id}"
	authenticator := fakeSessionAuthenticator(func(context.Context, string) (*session.Session, error) {
		return &session.Session{UserID: 42}, nil
	})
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
			mux := http.NewServeMux()
			mux.HandleFunc("GET "+route, func(w http.ResponseWriter, _ *http.Request) {
				if tt.startedBody != "" {
					w.Write([]byte(tt.startedBody))
				}
				panic(tt.panicValue)
			})
			next := SessionMiddleware(authenticator)(mux)
			handler := RequestIDMiddleware()(LoggingMiddleware(l)(RecoveryMiddleware(l)(next)))
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/conversations/42", nil)
			req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "test-session"})

			var recovered any
			func() {
				defer func() { recovered = recover() }()
				handler.ServeHTTP(rec, req)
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
					Route     string `json:"route"`
					Status    int    `json:"status"`
				}
				if err := decoder.Decode(&requestLog); err != nil {
					t.Fatalf("decode request log: %v", err)
				}
				if requestLog.RequestID != requestID || requestLog.Route != route || requestLog.Status != http.StatusInternalServerError {
					t.Fatalf("unexpected request log: %+v", requestLog)
				}
			}
		})
	}
}
