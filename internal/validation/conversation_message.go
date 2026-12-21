package validation

import (
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	ErrInvalidConversationMessageText = errors.New("message text must contain 1 to 4000 Unicode code points, must not be whitespace-only or contain U+0000")
	ErrInvalidClientMessageID         = errors.New("client message ID must be a UUID v4")
)

var clientMessageIDPattern = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func ValidateClientMessageID(id string) error {
	if !clientMessageIDPattern.MatchString(id) {
		return ErrInvalidClientMessageID
	}
	return nil
}

func ValidateConversationMessageText(text string) error {
	if !utf8.ValidString(text) || strings.ContainsRune(text, '\x00') {
		return ErrInvalidConversationMessageText
	}

	if utf8.RuneCountInString(text) > 4000 || strings.TrimSpace(text) == "" {
		return ErrInvalidConversationMessageText
	}

	return nil
}
