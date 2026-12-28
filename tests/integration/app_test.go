//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"chat/internal/app"
	"chat/internal/config"
	"chat/internal/dto"
	"chat/internal/migrate"
)

func TestAppRunClosesPostgresAfterPhotoProcessorStartupFailure(t *testing.T) {
	db := integrationDB(t)
	settings := testPostgresConfig(t)
	applicationName := "chat_startup_cleanup_" + rand.Text()
	t.Setenv("PGAPPNAME", applicationName)

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()

	err := app.Run(ctx, config.Config{
		HTTPAddr:     "127.0.0.1:0",
		Postgres:     settings,
		StorageDir:   t.TempDir(),
		MaxPhotoSize: 0,
	})
	const wantError = "create photo processor: maximum photo file size must be positive"
	if err == nil || err.Error() != wantError {
		t.Fatalf("app.Run error = %v, want %q", err, wantError)
	}

	// PostgreSQL may still be processing the connection termination.
	waitCtx, stopWaiting := context.WithTimeout(ctx, 5*time.Second)
	defer stopWaiting()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()

	for {
		var connected bool
		err := db.QueryRowContext(waitCtx, `
			SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE application_name = $1)
		`, applicationName).Scan(&connected)
		if err != nil {
			t.Fatalf("check app's PostgreSQL connection: %v", err)
		}
		if !connected {
			return
		}

		select {
		case <-waitCtx.Done():
			t.Fatal("PostgreSQL connection remained open after failed startup")
		case <-ticker.C:
		}
	}
}

func TestAppRunAuthentication(t *testing.T) {
	db := integrationDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot resolve migration directory")
	}
	if _, err := migrate.Up(ctx, db, os.DirFS(filepath.Join(filepath.Dir(source), "..", "..", "migrations"))); err != nil {
		t.Fatal(err)
	}
	var schema string
	if err := db.QueryRowContext(ctx, "SELECT current_schema()").Scan(&schema); err != nil {
		t.Fatal(err)
	}
	// app.Run opens its own pool; keep it in this test's isolated schema.
	t.Setenv("PGOPTIONS", "-c search_path="+schema)
	settings := testPostgresConfig(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}

	storageDirectory := t.TempDir()
	appCtx, stop := context.WithCancel(ctx)
	result := make(chan error, 1)
	go func() {
		result <- app.Run(appCtx, config.Config{
			HTTPAddr: address, Postgres: settings, SessionCookieSecure: false,
			StorageDir: storageDirectory, MaxPhotoSize: 5 * 1024 * 1024, MaxFileSize: 10 * 1024 * 1024,
		})
	}()
	t.Cleanup(func() {
		stop()
		select {
		case err := <-result:
			if err != nil {
				t.Errorf("app.Run: %v", err)
			}
		case <-time.After(12 * time.Second):
			t.Error("app.Run did not stop after cancellation")
		}
	})

	transport := &http.Transport{}
	client := &http.Client{Transport: transport, Timeout: 2 * time.Second}
	t.Cleanup(transport.CloseIdleConnections)
	baseURL := "http://" + address
	readyCtx, stopWaiting := context.WithTimeout(ctx, 10*time.Second)
	defer stopWaiting()
	for {
		req, err := http.NewRequestWithContext(readyCtx, http.MethodGet, baseURL+"/health", nil)
		if err != nil {
			t.Fatal(err)
		}
		response, err := client.Do(req)
		if err == nil {
			body, readErr := io.ReadAll(response.Body)
			response.Body.Close()
			if readErr != nil || response.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != `{"status":"ok"}` {
				t.Fatalf("unexpected health response: status=%d body=%q error=%v", response.StatusCode, body, readErr)
			}
			break
		}
		select {
		case <-readyCtx.Done():
			t.Fatalf("application did not become ready: %v", err)
		case <-time.After(20 * time.Millisecond):
		}
	}

	request := func(method, path, body string, cookie *http.Cookie, crossOrigin bool, wantStatus int) (*http.Response, []byte) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, baseURL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		if crossOrigin {
			req.Header.Set("Origin", "https://other.example")
			req.Header.Set("Sec-Fetch-Site", "cross-site")
		}
		return doAppRequest(t, client, req, wantStatus)
	}

	const registration = `{"username":"ivan","name":"Иван","password":"long personal password"}`
	request(http.MethodPost, "/auth/register", registration, nil, true, http.StatusForbidden)
	registered, body := request(http.MethodPost, "/auth/register", registration, nil, false, http.StatusCreated)
	var profile dto.UserResponse
	if err := json.Unmarshal(body, &profile); err != nil {
		t.Fatal(err)
	}
	if profile.ID <= 0 || profile.Username != "ivan" || profile.Name != "Иван" {
		t.Fatalf("unexpected registered profile: %+v", profile)
	}
	cookies := registered.Cookies()
	if len(cookies) != 1 || cookies[0].Name != "chat_session" || cookies[0].Secure || !cookies[0].HttpOnly {
		t.Fatal("app.Run must use the configured session cookie settings")
	}
	profilePath := "/users/" + strconv.FormatInt(profile.ID, 10)
	request(http.MethodGet, profilePath, "", nil, false, http.StatusUnauthorized)
	_, body = request(http.MethodGet, profilePath, "", cookies[0], false, http.StatusOK)
	var storedProfile dto.UserResponse
	if err := json.Unmarshal(body, &storedProfile); err != nil {
		t.Fatal(err)
	}

	if storedProfile.ID != profile.ID || storedProfile.Username != profile.Username || storedProfile.Name != profile.Name ||
		!storedProfile.CreatedAt.Equal(profile.CreatedAt.Truncate(time.Microsecond)) ||
		!storedProfile.UpdatedAt.Equal(profile.UpdatedAt.Truncate(time.Microsecond)) {
		t.Fatalf("profile read = %+v, want registered profile %+v with microsecond timestamp precision", storedProfile, profile)
	}
	otherRegistered, _ := request(http.MethodPost, "/auth/register",
		`{"username":"anna","name":"Anna","password":"another long password"}`, nil, false, http.StatusCreated)
	otherCookies := otherRegistered.Cookies()
	if len(otherCookies) != 1 {
		t.Fatal("second registration must create a session")
	}
	const login = `{"username":"ivan","password":"long personal password"}`
	secondLogin, _ := request(http.MethodPost, "/auth/login", login, nil, false, http.StatusOK)
	secondSessionCookies := secondLogin.Cookies()
	if len(secondSessionCookies) != 1 || secondSessionCookies[0].Value == cookies[0].Value {
		t.Fatal("login must create a separate session")
	}
	t.Run("direct conversation", func(t *testing.T) {
		testAppConversationDirect(t, ctx, db, client, baseURL, cookies[0], otherCookies[0])
	})
	t.Run("personal conversation", func(t *testing.T) {
		testAppConversationPersonal(t, ctx, db, client, baseURL, cookies[0], otherCookies[0])
	})
	t.Run("conversation messages", func(t *testing.T) {
		testAppConversationMessages(t, ctx, db, client, baseURL, cookies[0], otherCookies[0], secondSessionCookies[0])
	})
	t.Run("group conversation", func(t *testing.T) {
		testAppConversationGroup(t, ctx, db, client, baseURL, cookies[0], otherCookies[0])
	})
	t.Run("group management", func(t *testing.T) {
		testAppConversationGroupManagement(t, ctx, client, baseURL, cookies[0], otherCookies[0])
	})
	t.Run("notifications", func(t *testing.T) {
		testAppNotifications(t, ctx, client, baseURL, cookies[0], otherCookies[0])
	})
	t.Run("notification pagination", func(t *testing.T) {
		testAppNotificationPagination(t, ctx, db, client, baseURL, profile.ID)
	})
	t.Run("mention notification retry", func(t *testing.T) {
		testAppMentionNotificationRetry(t, ctx, db, client, baseURL, cookies[0], otherCookies[0])
	})
	t.Run("concurrent message retries", func(t *testing.T) {
		testAppConcurrentMessageRetries(t, ctx, db, client, baseURL, cookies[0], secondSessionCookies[0], otherCookies[0])
	})
	t.Run("group read receipts", func(t *testing.T) {
		testAppGroupReadReceipts(t, ctx, client, baseURL, cookies[0], secondSessionCookies[0], otherCookies[0])
	})
	t.Run("message search", func(t *testing.T) {
		testAppConversationMessageSearch(t, ctx, db, client, baseURL, cookies[0], otherCookies[0])
	})
	t.Run("message deletion", func(t *testing.T) {
		testAppConversationMessageDeletion(t, ctx, db, client, baseURL, cookies[0], secondSessionCookies[0], otherCookies[0])
	})
	t.Run("message editing", func(t *testing.T) {
		testAppConversationMessageEditing(t, ctx, db, client, baseURL, cookies[0], secondSessionCookies[0], otherCookies[0])
	})
	t.Run("message files", func(t *testing.T) {
		testAppConversationMessageFiles(t, ctx, db, client, baseURL, filepath.Join(storageDirectory, "conversations", "files"), cookies[0], secondSessionCookies[0], otherCookies[0])
	})
	t.Run("conversation list pagination", func(t *testing.T) {
		testAppConversationListPagination(t, ctx, db, client, baseURL, profile.ID)
	})
	t.Run("profile photo lifecycle", func(t *testing.T) {
		readPhoto := func(cookie *http.Cookie, wantStatus int) []byte {
			t.Helper()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+profilePath+"/photo", nil)
			if err != nil {
				t.Fatal(err)
			}
			if cookie != nil {
				req.AddCookie(cookie)
			}
			response, data := doAppRequest(t, client, req, wantStatus)
			if response.Header.Get("Cache-Control") != "no-store" || response.Header.Get("Set-Cookie") != "" {
				t.Fatal("photo read must disable caching without replacing the session")
			}
			if wantStatus == http.StatusOK && (response.Header.Get("Content-Type") != "image/png" ||
				response.Header.Get("X-Content-Type-Options") != "nosniff" || response.ContentLength != int64(len(data))) {
				t.Fatal("photo read must return PNG with its exact content length and nosniff")
			}
			return data
		}
		readPhoto(nil, http.StatusUnauthorized)
		readPhoto(cookies[0], http.StatusNotFound)
		upload := func(data []byte, contentType string, wantStatus int) {
			t.Helper()
			req, err := http.NewRequestWithContext(ctx, http.MethodPut, baseURL+profilePath+"/photo", bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", contentType)
			req.AddCookie(cookies[0])
			response, body := doAppRequest(t, client, req, wantStatus)
			if response.Header.Get("Cache-Control") != "no-store" || response.Header.Get("Set-Cookie") != "" {
				t.Fatal("photo upload must disable caching and must not replace the session")
			}
			if wantStatus == http.StatusNoContent && len(body) != 0 {
				t.Fatal("successful photo upload must have no response body")
			}
		}
		storedPhoto := func(want color.NRGBA) string {
			t.Helper()
			var filename string
			if err := db.QueryRowContext(ctx, "SELECT photo FROM users WHERE id = $1", profile.ID).Scan(&filename); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(filepath.Join(storageDirectory, "users", "photos", filename))
			if err != nil {
				t.Fatal(err)
			}
			for _, cookie := range []*http.Cookie{cookies[0], otherCookies[0]} {
				if received := readPhoto(cookie, http.StatusOK); !bytes.Equal(received, data) {
					t.Fatal("owner and another authenticated user must receive the current stored photo unchanged")
				}
			}
			img, err := png.Decode(bytes.NewReader(data))
			if err != nil || img.Bounds().Dx() != 256 || img.Bounds().Dy() != 256 {
				t.Fatalf("stored photo must be a 256 by 256 PNG: %v", err)
			}
			pixel := color.NRGBAModel.Convert(img.At(128, 128)).(color.NRGBA)
			// JPEG decoding may slightly change color values.
			if math.Abs(float64(pixel.R)-float64(want.R)) > 5 || math.Abs(float64(pixel.G)-float64(want.G)) > 5 ||
				math.Abs(float64(pixel.B)-float64(want.B)) > 5 || pixel.A != want.A {
				t.Fatalf("stored pixel=%+v, want approximately %+v", pixel, want)
			}
			return filename
		}
		source := image.NewNRGBA(image.Rect(0, 0, 16, 8))
		red := color.NRGBA{R: 255, A: 255}
		for y := range 8 {
			for x := range 16 {
				source.SetNRGBA(x, y, red)
			}
		}
		var jpegData bytes.Buffer
		if err := jpeg.Encode(&jpegData, source, &jpeg.Options{Quality: 100}); err != nil {
			t.Fatal(err)
		}
		upload(jpegData.Bytes(), "image/jpeg", http.StatusNoContent)
		first := storedPhoto(red)
		green := color.NRGBA{G: 255, A: 128}
		for y := range 8 {
			for x := range 16 {
				source.SetNRGBA(x, y, green)
			}
		}
		var pngData bytes.Buffer
		if err := png.Encode(&pngData, source); err != nil {
			t.Fatal(err)
		}
		upload(pngData.Bytes(), "image/png", http.StatusNoContent)
		second := storedPhoto(green)
		if second == first {
			t.Fatal("replacement must store a new file")
		}
		if _, err := os.Stat(filepath.Join(storageDirectory, "users", "photos", first)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("old photo must be removed after replacement: %v", err)
		}
		upload([]byte("not an image"), "image/png", http.StatusBadRequest)
		if filename := storedPhoto(green); filename != second {
			t.Fatal("invalid upload must preserve the previous photo reference and file")
		}
		entries, err := os.ReadDir(filepath.Join(storageDirectory, "users", "photos"))
		if err != nil || len(entries) != 1 {
			t.Fatalf("storage must contain only the current photo: entries=%d, error=%v", len(entries), err)
		}
		deletePhoto := func(cookie *http.Cookie, crossOrigin bool, wantStatus int) {
			t.Helper()
			req, err := http.NewRequestWithContext(ctx, http.MethodDelete, baseURL+profilePath+"/photo", nil)
			if err != nil {
				t.Fatal(err)
			}
			if cookie != nil {
				req.AddCookie(cookie)
			}
			if crossOrigin {
				req.Header.Set("Origin", "https://other.example")
				req.Header.Set("Sec-Fetch-Site", "cross-site")
			}
			response, body := doAppRequest(t, client, req, wantStatus)
			if response.Header.Get("Set-Cookie") != "" {
				t.Fatal("photo deletion must not replace the session")
			}
			if !crossOrigin && response.Header.Get("Cache-Control") != "no-store" {
				t.Fatal("photo deletion handled after origin protection must disable caching")
			}
			if wantStatus == http.StatusNoContent && len(body) != 0 {
				t.Fatal("successful photo deletion must have no response body")
			}
		}
		deletePhoto(nil, false, http.StatusUnauthorized)
		deletePhoto(otherCookies[0], false, http.StatusForbidden)
		deletePhoto(cookies[0], true, http.StatusForbidden)
		if filename := storedPhoto(green); filename != second {
			t.Fatal("rejected deletion must preserve the photo")
		}
		deletePhoto(cookies[0], false, http.StatusNoContent)
		var deletedPhoto *string
		var updatedAt time.Time
		if err := db.QueryRowContext(ctx, "SELECT photo, updated_at FROM users WHERE id = $1", profile.ID).Scan(&deletedPhoto, &updatedAt); err != nil {
			t.Fatal(err)
		}
		if deletedPhoto != nil {
			t.Fatal("deletion must clear the photo reference in PostgreSQL")
		}
		entries, err = os.ReadDir(filepath.Join(storageDirectory, "users", "photos"))
		if err != nil || len(entries) != 0 {
			t.Fatalf("deletion must remove the current file: entries=%d, error=%v", len(entries), err)
		}
		readPhoto(cookies[0], http.StatusNotFound)
		readPhoto(otherCookies[0], http.StatusNotFound)
		deletePhoto(cookies[0], false, http.StatusNoContent)
		var repeatedUpdatedAt time.Time
		if err := db.QueryRowContext(ctx, "SELECT photo, updated_at FROM users WHERE id = $1", profile.ID).Scan(&deletedPhoto, &repeatedUpdatedAt); err != nil {
			t.Fatal(err)
		}
		if deletedPhoto != nil || !repeatedUpdatedAt.Equal(updatedAt) {
			t.Fatal("repeated deletion must keep the photo absent and updated_at unchanged")
		}
	})
	_, personalData := request(http.MethodPost, "/conversations/personal", "", cookies[0], false, http.StatusOK)
	var personal dto.ConversationResponse
	if err := json.Unmarshal(personalData, &personal); err != nil {
		t.Fatal(err)
	}
	testAppConversationStreamsAfterLogout(t, ctx, client, baseURL, personal.ID, cookies[0], secondSessionCookies[0])
	request(http.MethodPost, "/conversations/personal", "", cookies[0], false, http.StatusUnauthorized)
	request(http.MethodPost, "/conversations/1/messages", `{"text":"after logout"}`, cookies[0], false, http.StatusUnauthorized)
	request(http.MethodGet, "/conversations/1/messages", "", cookies[0], false, http.StatusUnauthorized)
	request(http.MethodPost, "/conversations/direct", `{"recipient_username":"anna"}`, cookies[0], false, http.StatusUnauthorized)
	request(http.MethodGet, profilePath, "", cookies[0], false, http.StatusUnauthorized)

	request(http.MethodPost, "/auth/login", login, nil, true, http.StatusForbidden)
	loggedIn, _ := request(http.MethodPost, "/auth/login", login, nil, false, http.StatusOK)
	// Два успешных входа уже учтены в лимите.
	for range 8 {
		request(http.MethodPost, "/auth/login", `{"username":"missing","password":"wrong-password"}`, nil, false, http.StatusUnauthorized)
	}
	limited, body := request(http.MethodPost, "/auth/login", login, nil, false, http.StatusTooManyRequests)
	seconds, err := strconv.Atoi(limited.Header.Get("Retry-After"))
	if err != nil || seconds < 1 || seconds > 60 {
		t.Fatal("rate limit response must include Retry-After between 1 and 60 seconds")
	}
	if strings.TrimSpace(string(body)) != `{"error":"too many requests"}` || limited.Header.Get("Set-Cookie") != "" {
		t.Fatal("rate limit response must contain the public error and no new session cookie")
	}

	t.Run("event stream closes on shutdown", func(t *testing.T) {
		path := "/conversations/" + strconv.FormatInt(personal.ID, 10) + "/events"
		request(http.MethodGet, path, "", otherCookies[0], false, http.StatusNotFound)
		loginCookies := loggedIn.Cookies()
		if len(loginCookies) != 1 {
			t.Fatal("login must create a session")
		}
		stream := openConversationEventStream(t, ctx, client, baseURL+path, loginCookies[0])
		stop()
		if rest, err := io.ReadAll(stream); err != nil || len(rest) != 0 {
			t.Fatalf("stream did not end cleanly on shutdown: data = %q, error = %v", rest, err)
		}
	})
}

func doAppRequest(t *testing.T, client *http.Client, req *http.Request, wantStatus int) (*http.Response, []byte) {
	t.Helper()

	response, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()

	data, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}

	if response.StatusCode != wantStatus {
		t.Fatalf("%s %s: status=%d, want %d; body=%s", req.Method, req.URL.Path, response.StatusCode, wantStatus, data)
	}
	if response.Header.Get("X-Request-ID") == "" {
		t.Fatalf("%s %s: response with status %d has no X-Request-ID", req.Method, req.URL.Path, response.StatusCode)
	}

	return response, data
}
