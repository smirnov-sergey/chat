package handlers

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"mime"
	"mime/multipart"
	"net/http"
	"strconv"
	"unicode/utf8"

	"chat/internal/validation"
)

var (
	errInvalidRequestBody          = errors.New("invalid request body")
	errRequestBodyTooLarge         = errors.New("request body too large")
	errUnsupportedMediaType        = errors.New("Content-Type must be application/json")
	errUnsupportedPhotoMediaType   = errors.New("Content-Type must be image/jpeg or image/png")
	errUnsupportedMessageMediaType = errors.New("Content-Type must be application/json or multipart/form-data")
)

const multipartOverhead = 1 << 20
const multipartMemoryLimit = 1 << 20

func parsePositiveID(raw string) (int64, bool) {
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}

	return id, true
}

func decodeJSONRequest(w http.ResponseWriter, r *http.Request, maxBytes int64, request any) error {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return errUnsupportedMediaType
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)

	data, err := io.ReadAll(r.Body)
	if err != nil {
		return requestBodyError(err)
	}

	if !utf8.Valid(data) {
		return errInvalidRequestBody
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(request); err != nil {
		return requestBodyError(err)
	}

	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return requestBodyError(err)
	}

	return nil
}

func readPhotoRequest(w http.ResponseWriter, r *http.Request, maxBytes int64) ([]byte, error) {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || (mediaType != "image/jpeg" && mediaType != "image/png") {
		return nil, errUnsupportedPhotoMediaType
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)

	data, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, requestBodyError(err)
	}

	if len(data) == 0 {
		return nil, errInvalidRequestBody
	}

	return data, nil
}

func parseMessageMultipartForm(w http.ResponseWriter, r *http.Request, maxFileSize int64) error {
	maxBodySize := min(maxFileSize, math.MaxInt64-multipartOverhead) + multipartOverhead
	r.Body = http.MaxBytesReader(w, r.Body, maxBodySize)
	if err := r.ParseMultipartForm(multipartMemoryLimit); err != nil {
		if errors.Is(err, multipart.ErrMessageTooLarge) {
			return errRequestBodyTooLarge
		}
		return requestBodyError(err)
	}

	for name, values := range r.MultipartForm.Value {
		if (name != "text" && name != "client_message_id") || len(values) != 1 || !utf8.ValidString(values[0]) {
			return errInvalidRequestBody
		}
		if len(values[0]) > maxConversationMessageBodyBytes {
			return errRequestBodyTooLarge
		}
	}

	if len(r.MultipartForm.File) == 0 {
		return validation.ErrFileRequired
	}

	files := r.MultipartForm.File["file"]
	if len(r.MultipartForm.File) != 1 || len(files) != 1 {
		return errInvalidRequestBody
	}

	if files[0].Size > maxFileSize {
		return validation.ErrFileTooLarge
	}

	return nil
}

func requestBodyError(err error) error {
	var sizeError *http.MaxBytesError
	if errors.As(err, &sizeError) {
		return errRequestBodyTooLarge
	}
	return errInvalidRequestBody
}
