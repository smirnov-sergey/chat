package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"chat/internal/logger"
	"chat/internal/model/session"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestLoggingMiddleware(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /conversations/{id}", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("response body"))
	})
	mux.HandleFunc("POST /auth/logout", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	authenticator := fakeSessionAuthenticator(func(context.Context, string) (*session.Session, error) {
		return &session.Session{UserID: 42}, nil
	})

	for _, tt := range []struct {
		name        string
		method      string
		path        string
		route       string
		status      int
		withSession bool
		crossSite   bool
	}{
		{"authenticated route", http.MethodGet, "/conversations/private-path", "/conversations/{id}", http.StatusOK, true, false},
		{"no content", http.MethodPost, "/auth/logout", "/auth/logout", http.StatusNoContent, false, false},
		{"missing session", http.MethodGet, "/conversations/private-path", "", http.StatusUnauthorized, false, false},
		{"cross site", http.MethodPost, "/auth/logout", "", http.StatusForbidden, false, true},
		{"unmatched", http.MethodGet, "/private-path", "", http.StatusNotFound, true, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var output bytes.Buffer
			handler := RequestIDMiddleware()(LoggingMiddleware(logger.New(&output))(
				CrossOriginProtectionMiddleware()(SessionMiddleware(authenticator)(mux)),
			))
			req := httptest.NewRequest(tt.method, tt.path+"?token=private-query", strings.NewReader("private-body"))
			if tt.withSession {
				req.AddCookie(&http.Cookie{Name: "chat_session", Value: "private-cookie"})
			}
			if tt.crossSite {
				req.Header.Set("Sec-Fetch-Site", "cross-site")
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			var entry struct {
				Message    string `json:"msg"`
				RequestID  string `json:"request_id"`
				Method     string `json:"method"`
				Route      string `json:"route"`
				Status     int    `json:"status"`
				DurationMS *int64 `json:"duration_ms"`
			}
			if err := json.Unmarshal(output.Bytes(), &entry); err != nil {
				t.Fatalf("decode request log: %v", err)
			}
			if rec.Code != tt.status || entry.Status != tt.status {
				t.Fatalf("response status = %d, logged status = %d, want %d", rec.Code, entry.Status, tt.status)
			}
			if entry.Message != "request" || entry.RequestID == "" || entry.RequestID != rec.Header().Get("X-Request-ID") ||
				entry.Method != tt.method || entry.Route != tt.route || entry.DurationMS == nil || *entry.DurationMS < 0 {
				t.Fatalf("unexpected request log: %s", output.Bytes())
			}
			if strings.Contains(output.String(), "private-") {
				t.Fatal("request log includes a raw path, query, cookie or body")
			}
		})
	}
}

func TestLoggingMiddlewareCorrelatesInternalError(t *testing.T) {
	cause := errors.New("private details")
	sqlError := &pgconn.PgError{Code: "23503", Message: "private details"}
	for _, tt := range []struct {
		name      string
		err       error
		cause     error
		operation string
		sqlState  string
	}{
		{name: "network", err: &net.OpError{Op: "read", Net: "tcp", Err: cause}, cause: cause, operation: "read"},
		{name: "file", err: &fs.PathError{Op: "open", Path: "/private-path", Err: cause}, cause: cause, operation: "open"},
		{name: "postgres", err: sqlError, cause: sqlError, sqlState: "23503"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var output bytes.Buffer
			handler := RequestIDMiddleware()(LoggingMiddleware(logger.New(&output))(http.HandlerFunc(
				func(w http.ResponseWriter, _ *http.Request) {
					handleError(w, fmt.Errorf("operation failed: %w", tt.err))
				},
			)))
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", nil))

			if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "internal server error") {
				t.Fatalf("unexpected client response: %d %q", rec.Code, rec.Body.String())
			}
			for _, private := range []string{"private details", "/private-path"} {
				if strings.Contains(output.String(), private) || strings.Contains(rec.Body.String(), private) {
					t.Fatal("internal error details leaked")
				}
			}

			requestID := rec.Header().Get("X-Request-ID")
			decoder := json.NewDecoder(&output)
			for _, want := range []struct {
				level, message, errorType, operation, sqlState string
			}{
				{"ERROR", "internal HTTP error", fmt.Sprintf("%T", tt.cause), tt.operation, tt.sqlState},
				{"INFO", "request", "", "", ""},
			} {
				var entry struct {
					Level     string `json:"level"`
					Message   string `json:"msg"`
					RequestID string `json:"request_id"`
					ErrorType string `json:"error_type"`
					Operation string `json:"operation"`
					SQLState  string `json:"sqlstate"`
				}
				if err := decoder.Decode(&entry); err != nil {
					t.Fatalf("decode %q log: %v", want.message, err)
				}
				if requestID == "" || entry.RequestID != requestID || entry.Level != want.level ||
					entry.Message != want.message || entry.ErrorType != want.errorType ||
					entry.Operation != want.operation || entry.SQLState != want.sqlState {
					t.Fatalf("unexpected %q log: %+v", want.message, entry)
				}
			}
		})
	}
}
