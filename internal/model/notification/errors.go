package notification

import "errors"

var (
	ErrNotFound      = errors.New("notification not found")
	ErrInvalidCursor = errors.New("invalid notification cursor")
)
