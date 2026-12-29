package validation_test

import (
	"bytes"
	"errors"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"strings"
	"testing"

	"chat/internal/model/conversation"
	"chat/internal/validation"
)

func encodeUploadImage(t *testing.T, format string, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	var data bytes.Buffer
	var err error
	switch format {
	case "jpeg":
		err = jpeg.Encode(&data, img, nil)
	case "png":
		err = png.Encode(&data, img)
	case "gif":
		err = gif.Encode(&data, img, nil)
	default:
		t.Fatalf("unknown test image format %q", format)
	}
	if err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func TestValidateUpload(t *testing.T) {
	for _, tt := range []struct {
		name     string
		filename string
		format   string
		mimeType string
		width    int
		height   int
	}{
		{"JPEG", "Фото.jpg", "jpeg", "image/jpeg", 640, 480},
		{"JPEG uppercase extension", "image.JPEG", "jpeg", "image/jpeg", 32, 16},
		{"PNG", "image preview.PNG", "png", "image/png", 16, 32},
		{"maximum width", "wide.png", "png", "image/png", 4096, 1},
		{"maximum height", "tall.png", "png", "image/png", 1, 4096},
		{"maximum filename length", strings.Repeat("я", 251) + ".png", "png", "image/png", 1, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			data := encodeUploadImage(t, tt.format, tt.width, tt.height)
			file := bytes.NewReader(data)
			if _, err := file.Seek(1, io.SeekStart); err != nil {
				t.Fatal(err)
			}
			got, err := validation.ValidateUpload(tt.filename, file, int64(len(data)))
			if err != nil || got == nil {
				t.Fatalf("validate = (%+v, %v)", got, err)
			}
			wantMetadata := conversation.FileMetadata{ImageWidth: tt.width, ImageHeight: tt.height}
			if got.Filename != tt.filename || got.Size != int64(len(data)) || got.MimeType != tt.mimeType || got.Metadata != wantMetadata {
				t.Fatalf("file metadata = %+v, want filename %q, size %d, MIME type %q, metadata %+v", got, tt.filename, len(data), tt.mimeType, wantMetadata)
			}
			if actual, err := io.ReadAll(file); err != nil || !bytes.Equal(actual, data) {
				t.Fatal("validated file must be rewound and retain its original bytes")
			}
		})
	}
}

func TestValidateUploadRejectsInvalidContent(t *testing.T) {
	jpegData := encodeUploadImage(t, "jpeg", 32, 16)
	pngData := encodeUploadImage(t, "png", 16, 32)
	gifData := encodeUploadImage(t, "gif", 16, 32)
	truncatedPNG := pngData[:len(pngData)-12]
	if _, _, err := image.DecodeConfig(bytes.NewReader(truncatedPNG)); err != nil {
		t.Fatalf("truncated PNG must have a decodable header: %v", err)
	}
	for _, tt := range []struct {
		name     string
		filename string
		data     []byte
		maxSize  int64
		want     error
	}{
		{"empty", "empty.png", nil, 1024, validation.ErrInvalidFileSize},
		{"too large", "photo.png", pngData, int64(len(pngData) - 1), validation.ErrFileTooLarge},
		{"size checked before format", "file.png", []byte("not an image"), 1, validation.ErrFileTooLarge},
		{"PDF disguised as PNG", "file.png", []byte("%PDF-1.7"), 1024, validation.ErrUnsupportedMimeType},
		{"GIF", "image.gif", gifData, 1024, validation.ErrUnsupportedMimeType},
		{"GIF disguised as PNG", "image.png", gifData, 1024, validation.ErrUnsupportedMimeType},
		{"JPEG disguised as PNG", "image.png", jpegData, 4096, validation.ErrUnsupportedFileExtension},
		{"PNG disguised as JPEG", "image.jpg", pngData, 1024, validation.ErrUnsupportedFileExtension},
		{"missing extension", "image", pngData, 1024, validation.ErrUnsupportedFileExtension},
		{"unsupported extension", "image.pdf", pngData, 1024, validation.ErrUnsupportedFileExtension},
		{"truncated PNG", "image.png", truncatedPNG, 1024, validation.ErrInvalidImage},
		{"extension checked before full decoding", "image.jpg", truncatedPNG, 1024, validation.ErrUnsupportedFileExtension},
		{"width over limit", "image.png", encodeUploadImage(t, "png", 4097, 1), 1024 * 1024, validation.ErrInvalidImageDimensions},
		{"height over limit", "image.jpg", encodeUploadImage(t, "jpeg", 1, 4097), 1024 * 1024, validation.ErrInvalidImageDimensions},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := validation.ValidateUpload(tt.filename, bytes.NewReader(tt.data), tt.maxSize)
			if got != nil || !errors.Is(err, tt.want) {
				t.Fatalf("validate = (%+v, %v), want (nil, %v)", got, err, tt.want)
			}
		})
	}
}

func TestValidateUploadRejectsInvalidFilename(t *testing.T) {
	data := encodeUploadImage(t, "png", 1, 1)
	for _, filename := range []string{
		"", "   ", ".", "..", "../photo.png", `..\photo.png`, `C:\photo.png`,
		"folder/photo.png", "photo\x00.png", "photo\n.png", "photo\x7f.png", "\xff.png",
		strings.Repeat("я", 252) + ".png",
	} {
		t.Run(filename, func(t *testing.T) {
			got, err := validation.ValidateUpload(filename, bytes.NewReader(data), int64(len(data)))
			if got != nil || !errors.Is(err, validation.ErrInvalidFilename) {
				t.Fatalf("validate = (%+v, %v), want (nil, ErrInvalidFilename)", got, err)
			}
		})
	}
}

func TestValidateUploadRequiresFile(t *testing.T) {
	if got, err := validation.ValidateUpload("photo.png", nil, 1024); got != nil || !errors.Is(err, validation.ErrFileRequired) {
		t.Fatalf("validate = (%+v, %v), want (nil, ErrFileRequired)", got, err)
	}
}

func TestValidateUploadRequiresPositiveSizeLimit(t *testing.T) {
	data := encodeUploadImage(t, "png", 1, 1)
	for _, limit := range []int64{0, -1} {
		got, err := validation.ValidateUpload("photo.png", bytes.NewReader(data), limit)
		if got != nil || err == nil || err.Error() != "maximum file size must be positive" {
			t.Fatalf("validate with limit %d = (%+v, %v), want invalid size limit error", limit, got, err)
		}
	}
}

type uploadSeekError struct {
	io.ReadSeeker
	failAt int
	calls  int
	err    error
}

func (file *uploadSeekError) Seek(offset int64, whence int) (int64, error) {
	file.calls++
	if file.calls == file.failAt {
		return 0, file.err
	}
	return file.ReadSeeker.Seek(offset, whence)
}

func TestValidateUploadPropagatesSeekErrors(t *testing.T) {
	data := encodeUploadImage(t, "png", 1, 1)
	seekErr := errors.New("seek failed")
	for step := 1; step <= 4; step++ {
		file := &uploadSeekError{ReadSeeker: bytes.NewReader(data), failAt: step, err: seekErr}
		if got, err := validation.ValidateUpload("photo.png", file, int64(len(data))); got != nil || !errors.Is(err, seekErr) {
			t.Fatalf("seek %d: validate = (%+v, %v), want seek error", step, got, err)
		}
	}
}
