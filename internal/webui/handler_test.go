package webui_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"chat/internal/handlers"
	"chat/internal/webui"
)

func TestFrontendAndAPI(t *testing.T) {
	api := http.NewServeMux()
	api.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, r.URL.Query().Get("probe"))
	})
	handler := frontendHandler(t, handlers.SessionMiddleware(nil)(api))
	for _, test := range []struct {
		method string
		path   string
		status int
		body   string
	}{
		{"GET", "/", 200, "<h1>Chat</h1>"},
		{"HEAD", "/", 200, ""},
		{"GET", "/assets/index-test.js", 200, "console.log('Chat')"},
		{"GET", "/assets/", 404, ""},
		{"GET", "/assets/missing.js", 404, ""},
		{"GET", "/assets/../index.html", 404, ""},
		{"POST", "/", 405, ""},
		{"GET", "/health?probe=ok", 200, "ok"},
		{"GET", "/api/health?probe=ok", 200, "ok"},
		{"GET", "/api/conversations/events", 401, ""},
	} {
		t.Run(test.method+" "+test.path, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(test.method, test.path, nil))
			if response.Code != test.status {
				t.Fatalf("status = %d, want %d", response.Code, test.status)
			}
			if (test.body != "" && !strings.Contains(response.Body.String(), test.body)) ||
				(test.method == "HEAD" && response.Body.Len() != 0) {
				t.Errorf("unexpected body: %q", response.Body.String())
			}
		})
	}
}

func TestBrowserAPIUsesExistingRegistrationRateLimit(t *testing.T) {
	api := http.NewServeMux()
	api.HandleFunc("POST /auth/register", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
	})
	protected := handlers.AuthRateLimitMiddleware()(handlers.SessionMiddleware(nil)(api))
	handler := frontendHandler(t, protected)
	for i, path := range []string{
		"/api/auth/register", "/auth/register", "/api/auth/register",
		"/auth/register", "/api/auth/register", "/auth/register",
	} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest("POST", path, nil))
		want := http.StatusCreated
		if i == 5 {
			want = http.StatusTooManyRequests
		}
		if response.Code != want {
			t.Fatalf("request %d to %s returned %d, want %d", i+1, path, response.Code, want)
		}
	}
}

func frontendHandler(t *testing.T, api http.Handler) http.Handler {
	t.Helper()
	handler, err := webui.NewHandler(api, fstest.MapFS{
		"index.html":           {Data: []byte("<h1>Chat</h1>")},
		"assets/index-test.js": {Data: []byte("console.log('Chat')")},
	})
	if err != nil {
		t.Fatal(err)
	}
	return handler
}
