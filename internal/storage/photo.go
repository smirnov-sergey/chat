package storage

import (
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"os"
)

type photoFile interface {
	Write([]byte) (int, error)
	Sync() error
	Close() error
}

type PhotoStorage struct {
	root   *os.Root
	logger *slog.Logger
}

func NewPhotoStorage(directory string, logger *slog.Logger) (*PhotoStorage, error) {
	if err := os.MkdirAll(directory, 0700); err != nil {
		return nil, fmt.Errorf("create photo directory: %w", err)
	}

	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, fmt.Errorf("open photo directory: %w", err)
	}

	return &PhotoStorage{root: root, logger: logger}, nil
}

func (storage *PhotoStorage) Save(data []byte) (string, error) {
	filename := rand.Text()
	file, err := storage.root.OpenFile(filename, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", fmt.Errorf("create photo file: %w", err)
	}

	if err := storage.writePhoto(filename, file, data); err != nil {
		return "", err
	}

	return filename, nil
}

func (storage *PhotoStorage) Read(filename string) ([]byte, error) {
	data, err := storage.root.ReadFile(filename)
	if err != nil {
		return nil, fmt.Errorf("read photo file: %w", err)
	}

	return data, nil
}

func (storage *PhotoStorage) Delete(filename string) error {
	if err := storage.root.Remove(filename); err != nil && !errors.Is(err, os.ErrNotExist) {
		storage.logger.Warn("failed to delete user photo file", "error_type", fmt.Sprintf("%T", err))
		return fmt.Errorf("delete photo file: %w", err)
	}

	return nil
}

func (storage *PhotoStorage) Close() error {
	return storage.root.Close()
}

func (storage *PhotoStorage) writePhoto(filename string, file photoFile, data []byte) error {
	_, err := file.Write(data)
	if err == nil {
		err = file.Sync()
	}

	if err := errors.Join(err, file.Close()); err != nil {
		return fmt.Errorf("write photo file: %w", errors.Join(err, storage.Delete(filename)))
	}

	return nil
}
