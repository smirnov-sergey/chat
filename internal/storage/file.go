package storage

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"regexp"
)

var (
	ErrInvalidStorageKey = errors.New("invalid storage key")
	ErrFileTooLarge      = errors.New("file is too large")
	ErrEmptyFile         = errors.New("file is empty")
)

var storageKeyPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

type FileStorage struct {
	root        *os.Root
	maxFileSize int64
	logger      *slog.Logger
}

func NewFileStorage(directory string, maxFileSize int64, logger *slog.Logger) (*FileStorage, error) {
	if maxFileSize <= 0 {
		return nil, errors.New("maximum file size must be positive")
	}

	if err := os.MkdirAll(directory, 0700); err != nil {
		return nil, fmt.Errorf("create file storage directory: %w", err)
	}

	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, fmt.Errorf("open file storage directory: %w", err)
	}

	return &FileStorage{root: root, maxFileSize: maxFileSize, logger: logger}, nil
}

func (storage *FileStorage) Save(storageKey string, src io.Reader) (size int64, err error) {
	if !storageKeyPattern.MatchString(storageKey) {
		return 0, ErrInvalidStorageKey
	}

	tempName := ".tmp-" + rand.Text()
	file, err := storage.root.OpenFile(tempName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return 0, fmt.Errorf("create temporary file: %w", err)
	}

	defer func() {
		_ = file.Close()
		if cleanupErr := storage.root.Remove(tempName); cleanupErr != nil && !errors.Is(cleanupErr, os.ErrNotExist) {
			storage.logger.Warn("failed to remove temporary file", "error_type", fmt.Sprintf("%T", cleanupErr))
			if err != nil {
				err = errors.Join(err, fmt.Errorf("remove temporary file: %w", cleanupErr))
			}
		}
	}()

	size, err = io.Copy(file, io.LimitReader(src, storage.maxFileSize))
	if err != nil {
		return 0, fmt.Errorf("copy file content: %w", err)
	}

	if size == 0 {
		return 0, ErrEmptyFile
	}

	if size == storage.maxFileSize {
		var extra [1]byte
		if _, err := io.ReadFull(src, extra[:]); err == nil {
			return 0, ErrFileTooLarge
		} else if !errors.Is(err, io.EOF) {
			return 0, fmt.Errorf("check file size: %w", err)
		}
	}

	if err := file.Sync(); err != nil {
		return 0, fmt.Errorf("sync temporary file: %w", err)
	}

	if err := file.Close(); err != nil {
		return 0, fmt.Errorf("close temporary file: %w", err)
	}

	// Publish the completed file without replacing an existing storage key.
	if err := storage.root.Link(tempName, storageKey); err != nil {
		return 0, fmt.Errorf("publish file: %w", err)
	}

	return size, nil
}

func (storage *FileStorage) Open(storageKey string) (io.ReadSeekCloser, error) {
	if !storageKeyPattern.MatchString(storageKey) {
		return nil, ErrInvalidStorageKey
	}

	file, err := storage.root.Open(storageKey)
	if err != nil {
		return nil, fmt.Errorf("open file: %w", err)
	}

	return file, nil
}

func (storage *FileStorage) Delete(storageKey string) error {
	if !storageKeyPattern.MatchString(storageKey) {
		return ErrInvalidStorageKey
	}

	if err := storage.root.Remove(storageKey); err != nil && !errors.Is(err, os.ErrNotExist) {
		storage.logger.Warn("failed to delete file", "error_type", fmt.Sprintf("%T", err))
		return fmt.Errorf("delete file: %w", err)
	}

	return nil
}

func (storage *FileStorage) Close() error {
	return storage.root.Close()
}
