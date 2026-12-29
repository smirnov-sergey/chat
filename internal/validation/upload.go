package validation

import (
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"chat/internal/model/conversation"
)

const (
	maxFilenameLength = 255
	maxImageDimension = 4096
)

var (
	ErrFileRequired             = errors.New("file is required")
	ErrInvalidFilename          = errors.New("invalid filename")
	ErrInvalidFileSize          = errors.New("file size must be positive")
	ErrFileTooLarge             = errors.New("file is too large")
	ErrUnsupportedMimeType      = errors.New("unsupported mime type")
	ErrUnsupportedFileExtension = errors.New("unsupported file extension")
	ErrInvalidImage             = errors.New("invalid image")
	ErrInvalidImageDimensions   = errors.New("image dimensions must be between 1 and 4096 pixels")
	ErrInvalidDOCX              = errors.New("invalid DOCX document")
)

var supportedFileExtensions = map[string]string{
	".docx": docxMimeType,
	".pdf":  "application/pdf",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".png":  "image/png",
}

// ValidateUpload verifies the original bytes and leaves the file ready to read from the beginning.
func ValidateUpload(filename string, file conversation.MessageFileReader, maxFileSize int64) (*conversation.MessageFile, error) {
	if file == nil {
		return nil, ErrFileRequired
	}
	if err := validateFilename(filename); err != nil {
		return nil, err
	}
	if maxFileSize <= 0 {
		return nil, errors.New("maximum file size must be positive")
	}

	size, err := file.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, fmt.Errorf("determine file size: %w", err)
	}
	if size <= 0 {
		return nil, ErrInvalidFileSize
	}
	if size > maxFileSize {
		return nil, ErrFileTooLarge
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, fmt.Errorf("seek to file header: %w", err)
	}

	upload := &conversation.MessageFile{Filename: filename, Size: size}
	header := make([]byte, min(size, 512))
	if _, err := io.ReadFull(file, header); err != nil {
		return nil, fmt.Errorf("read file header: %w", err)
	}

	mimeType := http.DetectContentType(header)
	switch mimeType {
	case "application/pdf":
		if !isSupportedFileExtension(filename, mimeType) {
			return nil, ErrUnsupportedFileExtension
		}
		upload.MimeType = mimeType
	case "application/zip":
		if err := validateDOCX(file, size); err != nil {
			return nil, err
		}
		if !isSupportedFileExtension(filename, docxMimeType) {
			return nil, ErrUnsupportedFileExtension
		}
		upload.MimeType = docxMimeType
	default:
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return nil, fmt.Errorf("seek to image header: %w", err)
		}

		if err := validateImage(file, upload); err != nil {
			return nil, err
		}
	}

	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, fmt.Errorf("rewind validated file: %w", err)
	}

	return upload, nil
}

func validateImage(file io.ReadSeeker, upload *conversation.MessageFile) error {
	config, format, err := image.DecodeConfig(io.LimitReader(file, upload.Size))
	if errors.Is(err, image.ErrFormat) {
		return ErrUnsupportedMimeType
	}
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidImage, err)
	}
	var mimeType string
	switch format {
	case "jpeg":
		mimeType = "image/jpeg"
	case "png":
		mimeType = "image/png"
	default:
		return ErrUnsupportedMimeType
	}

	if !isSupportedFileExtension(upload.Filename, mimeType) {
		return ErrUnsupportedFileExtension
	}

	if config.Width < 1 || config.Height < 1 || config.Width > maxImageDimension || config.Height > maxImageDimension {
		return ErrInvalidImageDimensions
	}

	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("seek to image content: %w", err)
	}

	if _, _, err := image.Decode(io.LimitReader(file, upload.Size)); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidImage, err)
	}

	upload.MimeType = mimeType
	upload.Metadata = conversation.FileMetadata{ImageWidth: config.Width, ImageHeight: config.Height}

	return nil
}

func isSupportedFileExtension(filename, mimeType string) bool {
	extension := strings.ToLower(filepath.Ext(filename))
	expectedMimeType, ok := supportedFileExtensions[extension]

	return ok && expectedMimeType == mimeType
}

func validateFilename(filename string) error {
	if !utf8.ValidString(filename) || utf8.RuneCountInString(filename) > maxFilenameLength ||
		strings.TrimSpace(filename) == "" || filename == "." || filename == ".." ||
		strings.ContainsAny(filename, `/\`) || strings.ContainsFunc(filename, unicode.IsControl) {
		return ErrInvalidFilename
	}
	return nil
}
