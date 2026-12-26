package storage_test

import (
	"errors"
	"io"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"chat/internal/storage"
)

const (
	firstFileKey  = "11111111-1111-4111-8111-111111111111"
	secondFileKey = "22222222-2222-4222-8222-222222222222"
)

func openFileStorage(t *testing.T, directory string, maxSize int64) *storage.FileStorage {
	t.Helper()
	files, err := storage.NewFileStorage(directory, maxSize, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { files.Close() })
	return files
}

func TestFileStorageSaveOpenDelete(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "conversations", "files")
	files := openFileStorage(t, directory, 64)
	const content = "original image bytes"
	if size, err := files.Save(firstFileKey, strings.NewReader(content)); err != nil || size != int64(len(content)) {
		t.Fatalf("save = (%d, %v), want size %d", size, err, len(content))
	}
	if size, err := files.Save(secondFileKey, strings.NewReader(content)); err != nil || size != int64(len(content)) {
		t.Fatalf("save another file = (%d, %v)", size, err)
	}
	entries, err := os.ReadDir(directory)
	if err != nil || len(entries) != 2 || entries[0].Name() != firstFileKey || entries[1].Name() != secondFileKey {
		t.Fatalf("storage entries = %v, error = %v, want only the two completed files", entries, err)
	}
	if got, err := os.ReadFile(filepath.Join(directory, firstFileKey)); err != nil || string(got) != content {
		t.Fatalf("stored data = (%q, %v), want %q", got, err, content)
	}
	if err := files.Close(); err != nil {
		t.Fatal(err)
	}
	files = openFileStorage(t, directory, 64)
	file, err := files.Open(firstFileKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Seek(9, io.SeekStart); err != nil {
		file.Close()
		t.Fatal(err)
	}
	got, err := io.ReadAll(file)
	file.Close()
	if err != nil || string(got) != content[9:] {
		t.Fatalf("seek and read = (%q, %v), want %q", got, err, content[9:])
	}
	for range 2 {
		if err := files.Delete(firstFileKey); err != nil {
			t.Fatalf("delete must be idempotent: %v", err)
		}
	}
	if file, err := files.Open(firstFileKey); !errors.Is(err, os.ErrNotExist) || file != nil {
		t.Fatalf("open deleted file = (%v, %v), want os.ErrNotExist", file, err)
	}
	if got, err := os.ReadFile(filepath.Join(directory, secondFileKey)); err != nil || string(got) != content {
		t.Fatal("deleting one file must preserve the other")
	}
}

type fileErrorReader struct {
	err error
}

func (reader fileErrorReader) Read([]byte) (int, error) {
	return 0, reader.err
}

func TestFileStorageSizeAndCleanup(t *testing.T) {
	readErr := errors.New("read failed")
	for _, tt := range []struct {
		name   string
		source io.Reader
		want   error
	}{
		{"empty", strings.NewReader(""), storage.ErrEmptyFile},
		{"one byte over limit", strings.NewReader("123456"), storage.ErrFileTooLarge},
		{"read failure", io.MultiReader(strings.NewReader("123"), fileErrorReader{readErr}), readErr},
		{"read failure at limit", io.MultiReader(strings.NewReader("12345"), fileErrorReader{readErr}), readErr},
	} {
		t.Run(tt.name, func(t *testing.T) {
			directory := t.TempDir()
			files := openFileStorage(t, directory, 5)
			if size, err := files.Save(firstFileKey, tt.source); !errors.Is(err, tt.want) || size != 0 {
				t.Fatalf("save = (%d, %v), want (0, %v)", size, err, tt.want)
			}
			if entries, err := os.ReadDir(directory); err != nil || len(entries) != 0 {
				t.Fatalf("failed save left files: %v, error = %v", entries, err)
			}
			if size, err := files.Save(firstFileKey, strings.NewReader("12345")); size != 5 || err != nil {
				t.Fatalf("retry at exact limit = (%d, %v), want (5, nil)", size, err)
			}
		})
	}
	files := openFileStorage(t, t.TempDir(), math.MaxInt64)
	if size, err := files.Save(firstFileKey, strings.NewReader("12345")); size != 5 || err != nil {
		t.Fatalf("save with maximum int64 limit = (%d, %v), want (5, nil)", size, err)
	}
}

type fileReaderFunc func([]byte) (int, error)

func (read fileReaderFunc) Read(p []byte) (int, error) {
	return read(p)
}

func TestFileStoragePublishesOnlyCompletedFile(t *testing.T) {
	directory := t.TempDir()
	files := openFileStorage(t, directory, 64)
	content := strings.NewReader("original image bytes")
	source := fileReaderFunc(func(p []byte) (int, error) {
		if _, err := os.Stat(filepath.Join(directory, firstFileKey)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("file became visible before the stream completed: %v", err)
		}
		return content.Read(p)
	})
	if _, err := files.Save(firstFileKey, source); err != nil {
		t.Fatal(err)
	}
	if _, err := files.Save(firstFileKey, strings.NewReader("replacement")); !errors.Is(err, os.ErrExist) {
		t.Fatalf("duplicate storage key error = %v, want os.ErrExist", err)
	}
	if got, err := os.ReadFile(filepath.Join(directory, firstFileKey)); err != nil || string(got) != "original image bytes" {
		t.Fatal("duplicate storage key must preserve original bytes")
	}
	if entries, err := os.ReadDir(directory); err != nil || len(entries) != 1 || entries[0].Name() != firstFileKey {
		t.Fatalf("storage entries = %v, error = %v, want only original file", entries, err)
	}
}

func TestFileStorageConcurrentSave(t *testing.T) {
	directory := t.TempDir()
	files := openFileStorage(t, directory, 64)
	type result struct {
		content string
		err     error
	}
	results := make(chan result, 2)
	for _, content := range []string{"first file", "second file"} {
		go func() {
			_, err := files.Save(firstFileKey, strings.NewReader(content))
			results <- result{content, err}
		}()
	}
	var saved string
	for range 2 {
		got := <-results
		if got.err == nil {
			if saved != "" {
				t.Fatal("both concurrent saves succeeded")
			}
			saved = got.content
		} else if !errors.Is(got.err, os.ErrExist) {
			t.Fatalf("concurrent save error = %v, want os.ErrExist", got.err)
		}
	}
	if got, err := os.ReadFile(filepath.Join(directory, firstFileKey)); saved == "" || err != nil || string(got) != saved {
		t.Fatalf("published content = (%q, %v), want %q", got, err, saved)
	}
	if entries, err := os.ReadDir(directory); err != nil || len(entries) != 1 {
		t.Fatalf("concurrent save left unexpected files: %v, error = %v", entries, err)
	}
}

func TestFileStorageRejectsInvalidKeys(t *testing.T) {
	parent := t.TempDir()
	outside := filepath.Join(parent, "outside")
	if err := os.WriteFile(outside, []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(parent, "files")
	files := openFileStorage(t, directory, 64)
	for _, key := range []string{"", ".", "../outside", outside, "sub/" + firstFileKey, "{11111111-1111-4111-8111-111111111111}", "AAAAAAAA-AAAA-4AAA-8AAA-AAAAAAAAAAAA", "11111111-1111-1111-8111-111111111111"} {
		t.Run(key, func(t *testing.T) {
			if _, err := files.Save(key, strings.NewReader("data")); !errors.Is(err, storage.ErrInvalidStorageKey) {
				t.Fatalf("save error = %v, want ErrInvalidStorageKey", err)
			}
			if f, err := files.Open(key); f != nil || !errors.Is(err, storage.ErrInvalidStorageKey) {
				t.Fatalf("open = (%v, %v), want ErrInvalidStorageKey", f, err)
			}
			if err := files.Delete(key); !errors.Is(err, storage.ErrInvalidStorageKey) {
				t.Fatalf("delete error = %v, want ErrInvalidStorageKey", err)
			}
		})
	}
	if got, err := os.ReadFile(outside); err != nil || string(got) != "outside" {
		t.Fatal("outside file must remain unchanged")
	}
	if entries, err := os.ReadDir(directory); err != nil || len(entries) != 0 {
		t.Fatalf("invalid keys created files: %v, error = %v", entries, err)
	}
}

func TestNewFileStorageRejectsInvalidSettings(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"", file, filepath.Join(file, "files")} {
		if files, err := storage.NewFileStorage(dir, 64, logger); files != nil || err == nil {
			t.Fatalf("invalid directory %q: storage = %v, error = %v", dir, files, err)
		}
	}
	for _, limit := range []int64{0, -1} {
		if files, err := storage.NewFileStorage(t.TempDir(), limit, logger); files != nil || err == nil {
			t.Fatalf("invalid limit %d: storage = %v, error = %v", limit, files, err)
		}
	}
}
