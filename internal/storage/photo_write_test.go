package storage

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"chat/internal/logger"
)

type fakePhotoFile struct {
	writeErr error
	syncErr  error
	closeErr error
	data     []byte
	calls    []string
}

func (file *fakePhotoFile) Write(data []byte) (int, error) {
	file.calls = append(file.calls, "write")
	file.data = bytes.Clone(data)
	if file.writeErr != nil {
		return 0, file.writeErr
	}
	return len(data), nil
}

func (file *fakePhotoFile) Sync() error {
	file.calls = append(file.calls, "sync")
	return file.syncErr
}

func (file *fakePhotoFile) Close() error {
	file.calls = append(file.calls, "close")
	return file.closeErr
}

var _ photoFile = (*fakePhotoFile)(nil)

func TestWritePhoto(t *testing.T) {
	photos, err := NewPhotoStorage(t.TempDir(), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { photos.Close() })

	writeErr := errors.New("write failed")
	syncErr := errors.New("sync failed")
	closeErr := errors.New("close failed")
	for _, tt := range []struct {
		name     string
		writeErr error
		syncErr  error
		closeErr error
		calls    []string
	}{
		{"success", nil, nil, nil, []string{"write", "sync", "close"}},
		{"write failure skips sync but closes file", writeErr, nil, nil, []string{"write", "close"}},
		{"sync failure closes file", nil, syncErr, nil, []string{"write", "sync", "close"}},
		{"close failure", nil, nil, closeErr, []string{"write", "sync", "close"}},
		{"write and close failures", writeErr, nil, closeErr, []string{"write", "close"}},
		{"sync and close failures", nil, syncErr, closeErr, []string{"write", "sync", "close"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			file := &fakePhotoFile{writeErr: tt.writeErr, syncErr: tt.syncErr, closeErr: tt.closeErr}
			data := []byte("prepared photo")
			err := photos.writePhoto("photo", file, data)
			if !slices.Equal(file.calls, tt.calls) || !bytes.Equal(file.data, data) {
				t.Fatalf("calls=%v, data=%q; want calls=%v and unchanged data", file.calls, file.data, tt.calls)
			}
			if tt.writeErr == nil && tt.syncErr == nil && tt.closeErr == nil && err != nil {
				t.Fatalf("successful save error = %v, want nil", err)
			}
			for _, want := range []error{tt.writeErr, tt.syncErr, tt.closeErr} {
				if want != nil && !errors.Is(err, want) {
					t.Errorf("error=%v must preserve %v", err, want)
				}
			}
		})
	}
}

func TestWritePhotoLogsCleanupFailure(t *testing.T) {
	directory := t.TempDir()
	const filename = "unfinished-photo"
	if err := os.MkdirAll(filepath.Join(directory, filename, "child"), 0700); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	photos, err := NewPhotoStorage(directory, logger.New(&output))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { photos.Close() })

	writeErr := errors.New("write failed")
	err = photos.writePhoto(filename, &fakePhotoFile{writeErr: writeErr}, nil)
	var removeErr *os.PathError
	if !errors.Is(err, writeErr) || !errors.As(err, &removeErr) {
		t.Fatalf("error = %v, want both write and removal errors", err)
	}

	var entry struct {
		Level string `json:"level"`
	}
	if err := json.Unmarshal(output.Bytes(), &entry); err != nil {
		t.Fatalf("decode cleanup warning: %v", err)
	}
	if entry.Level != "WARN" {
		t.Fatalf("cleanup log level = %q, want WARN", entry.Level)
	}
}
