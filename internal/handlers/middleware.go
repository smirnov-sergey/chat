package handlers

import (
	"context"
	"crypto/rand"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"chat/internal/model/session"
)

const (
	loginRequestsPerMinute        = 10
	registrationRequestsPerMinute = 5
	maxRateLimitClients           = 10000
)

type SessionAuthenticator interface {
	Authenticate(ctx context.Context, token string) (*session.Session, error)
}

func RequestIDMiddleware() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requestID := rand.Text()
			ctx := context.WithValue(r.Context(), requestIDContextKey{}, requestID)
			w.Header().Set("X-Request-ID", requestID)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func LoggingMiddleware(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			writer := &statusResponseWriter{ResponseWriter: w}
			next.ServeHTTP(writer, r)

			route := r.Pattern
			if _, path, ok := strings.Cut(route, " "); ok {
				route = path
			}
			status := writer.status
			if status == 0 {
				status = http.StatusOK
			}
			requestID, _ := r.Context().Value(requestIDContextKey{}).(string)
			for _, failure := range writer.internalErrors {
				logHTTPError(r.Context(), logger, requestID, failure)
			}

			requestLogger := logger
			if writer.conversationMessageID > 0 {
				requestLogger = logger.With("conversation_message_id", writer.conversationMessageID)
			}

			requestLogger.InfoContext(r.Context(), "request",
				"request_id", requestID,
				"method", r.Method,
				"route", route,
				"status", status,
				"duration_ms", time.Since(start).Milliseconds(),
			)
		})
	}
}

func RecoveryMiddleware(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			writer, ok := w.(*statusResponseWriter)
			if !ok {
				writer = &statusResponseWriter{ResponseWriter: w}
			}

			defer func() {
				recovered := recover()
				if recovered == nil {
					return
				}
				if recovered == http.ErrAbortHandler {
					panic(recovered)
				}

				requestID, _ := r.Context().Value(requestIDContextKey{}).(string)
				logger.ErrorContext(r.Context(), "HTTP handler panic",
					"request_id", requestID,
					"panic_type", fmt.Sprintf("%T", recovered),
					"stack", string(debug.Stack()),
				)

				if writer.status != 0 {
					// Let net/http abort a partial response without logging the panic again.
					panic(http.ErrAbortHandler)
				}
				writeError(writer, http.StatusInternalServerError, errInternalServer)
			}()

			next.ServeHTTP(writer, r)
		})
	}
}

type statusResponseWriter struct {
	http.ResponseWriter
	status                int
	internalErrors        []httpError
	conversationMessageID int64
}

func (w *statusResponseWriter) WriteHeader(status int) {
	if w.status == 0 && (status >= 200 || status == http.StatusSwitchingProtocols) {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusResponseWriter) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(data)
}

func (w *statusResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func CrossOriginProtectionMiddleware() func(http.Handler) http.Handler {
	protection := http.NewCrossOriginProtection()
	protection.SetDenyHandler(http.HandlerFunc(crossOriginDenied))
	return protection.Handler
}

func AuthRateLimitMiddleware() func(http.Handler) http.Handler {
	login := newRequestLimiter(loginRequestsPerMinute, maxRateLimitClients)
	registration := newRequestLimiter(registrationRequestsPerMinute, maxRateLimitClients)

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var limiter *requestLimiter

			if r.Method == http.MethodPost {
				switch r.URL.Path {
				case "/auth/login":
					limiter = login
				case "/auth/register":
					limiter = registration
				}
			}

			if limiter == nil {
				next.ServeHTTP(w, r)
				return
			}

			w.Header().Set("Cache-Control", "no-store")

			peer, err := netip.ParseAddrPort(r.RemoteAddr)
			if err != nil {
				handleError(w, err)
				return
			}

			allowed, retryAfter := limiter.allow(peer.Addr().Unmap(), time.Now())
			if !allowed {
				seconds := (retryAfter + time.Second - 1) / time.Second
				w.Header().Set("Retry-After", strconv.FormatInt(int64(seconds), 10))
				handleError(w, errTooManyRequests)
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

func SessionMiddleware(sessionAuthenticator SessionAuthenticator) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/health", "/auth/register", "/auth/login", "/auth/logout":
				next.ServeHTTP(w, r)
				return
			}

			w.Header().Set("Cache-Control", "no-store")
			authenticatedSession, err := authenticateSession(r, sessionAuthenticator)
			if err != nil {
				handleError(w, err)
				return
			}

			ctx := context.WithValue(r.Context(), sessionContextKey{}, authenticatedSession)
			authenticatedRequest := r.WithContext(ctx)
			// Preserve the pattern for request logging even if the handler panics.
			defer func() {
				r.Pattern = authenticatedRequest.Pattern
			}()
			next.ServeHTTP(w, authenticatedRequest)
		})
	}
}

func authenticateSession(r *http.Request, authenticator SessionAuthenticator) (*session.Session, error) {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil || cookie.Value == "" {
		return nil, session.ErrInvalid
	}

	return authenticator.Authenticate(r.Context(), cookie.Value)
}
