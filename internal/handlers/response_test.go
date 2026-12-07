package handlers

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"chat/internal/dto"
	"chat/internal/logger"
)

func TestWritePNG(t *testing.T) {
	data := []byte{137, 'P', 'N', 'G', 13, 10, 26, 10, 0}
	rec := httptest.NewRecorder()
	writePNG(rec, data)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), data) {
		t.Fatal("PNG response must preserve the binary data without appending a newline")
	}
	if rec.Header().Get("Content-Type") != "image/png" || rec.Header().Get("Content-Length") != "9" ||
		rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("unexpected PNG headers: %v", rec.Header())
	}
}

func TestWritePNGDoesNotRetryAfterWriteError(t *testing.T) {
	w := &failedResponseWriter{header: make(http.Header)}
	writePNG(w, []byte("PNG"))
	if w.status != http.StatusOK || w.headerCalls != 1 || w.writeCalls != 1 {
		t.Fatal("a failed binary response must not attempt a second response")
	}
}

func TestWriteJSON(t *testing.T) {
	for _, tt := range []struct {
		name     string
		status   int
		response any
		wantCode int
		wantBody string
	}{
		{
			name:     "success",
			status:   http.StatusOK,
			response: dto.HealthResponse{Status: "ok"},
			wantCode: http.StatusOK,
			wantBody: "{\"status\":\"ok\"}\n",
		},
		{
			name:     "custom status and Unicode",
			status:   http.StatusCreated,
			response: map[string]string{"name": "Иван"},
			wantCode: http.StatusCreated,
			wantBody: "{\"name\":\"Иван\"}\n",
		},
		{
			name:     "marshal error",
			status:   http.StatusCreated,
			response: make(chan int),
			wantCode: http.StatusInternalServerError,
			wantBody: "{\"error\":\"internal server error\"}\n",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			writeJSON(rec, tt.status, tt.response)
			if rec.Code != tt.wantCode {
				t.Errorf("status = %d, want %d", rec.Code, tt.wantCode)
			}
			if got := rec.Header().Get("Content-Type"); got != "application/json" {
				t.Errorf("Content-Type = %q, want application/json", got)
			}
			if got := rec.Body.String(); got != tt.wantBody {
				t.Errorf("body = %q, want %q", got, tt.wantBody)
			}
		})
	}
}

type failedResponseWriter struct {
	header      http.Header
	status      int
	headerCalls int
	writeCalls  int
}

func (w *failedResponseWriter) Header() http.Header {
	return w.header
}

func (w *failedResponseWriter) WriteHeader(status int) {
	w.status = status
	w.headerCalls++
}

func (w *failedResponseWriter) Write([]byte) (int, error) {
	w.writeCalls++
	return 0, errors.New("connection closed")
}

func TestWriteJSONDoesNotRetryAfterWriteError(t *testing.T) {
	w := &failedResponseWriter{header: make(http.Header)}
	writeJSON(w, http.StatusOK, dto.HealthResponse{Status: "ok"})
	if w.status != http.StatusOK || w.headerCalls != 1 || w.writeCalls != 1 {
		t.Fatalf("status = %d, header calls = %d, write calls = %d; want 200, 1, 1",
			w.status, w.headerCalls, w.writeCalls)
	}
}

func TestResponseErrorsAreLogged(t *testing.T) {
	for _, tt := range []struct {
		name       string
		write      http.HandlerFunc
		wantStages []string
		wantStatus int
	}{
		{
			name: "invalid JSON response and failed fallback write",
			write: func(w http.ResponseWriter, _ *http.Request) {
				writeJSON(w, http.StatusOK, make(chan int))
			},
			wantStages: []string{"marshal_response", "write_response"},
			wantStatus: http.StatusInternalServerError,
		},
		{
			name: "failed PNG write",
			write: func(w http.ResponseWriter, _ *http.Request) {
				writePNG(w, []byte("PNG"))
			},
			wantStages: []string{"write_photo_response"},
			wantStatus: http.StatusOK,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var output bytes.Buffer
			handler := RequestIDMiddleware()(LoggingMiddleware(logger.New(&output))(tt.write))
			w := &failedResponseWriter{header: make(http.Header)}
			handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/health", nil))

			if w.status != tt.wantStatus || w.writeCalls != 1 {
				t.Fatalf("status = %d, writes = %d, want %d and 1", w.status, w.writeCalls, tt.wantStatus)
			}
			if bytes.Contains(output.Bytes(), []byte("connection closed")) {
				t.Fatal("raw write error leaked")
			}

			decoder := json.NewDecoder(&output)
			requestID := w.Header().Get("X-Request-ID")
			for _, stage := range tt.wantStages {
				var entry struct {
					Level     string `json:"level"`
					RequestID string `json:"request_id"`
					Stage     string `json:"stage"`
				}
				if err := decoder.Decode(&entry); err != nil {
					t.Fatalf("decode response error log: %v", err)
				}
				if requestID == "" || entry.RequestID != requestID || entry.Level != "ERROR" || entry.Stage != stage {
					t.Fatalf("log = %+v, want ERROR at %q for request %q", entry, stage, requestID)
				}
			}
		})
	}
}
