package validation_test

import (
	"errors"
	"strings"
	"testing"

	"chat/internal/validation"
)

func TestValidateConversationMessageText(t *testing.T) {
	for _, tt := range []struct {
		name  string
		text  string
		valid bool
	}{
		{"empty", "", false},
		{"whitespace", " \n\r\t", false},
		{"Unicode whitespace", "\u00a0\u2003\u2028", false},
		{"single rune", "я", true},
		{"formatting preserved", "  Привет 👋\n\tмир  ", true},
		{"ASCII limit", strings.Repeat("a", 4000), true},
		{"ASCII over limit", strings.Repeat("a", 4001), false},
		{"Unicode limit", strings.Repeat("👋", 4000), true},
		{"Unicode over limit", strings.Repeat("я", 4001), false},
		{"combining code points", strings.Repeat("e\u0301", 2000), true},
		{"combining over limit", strings.Repeat("e\u0301", 2000) + "a", false},
		{"whitespace counts toward limit", "a" + strings.Repeat(" ", 4000), false},
		{"null", "hello\x00world", false},
		{"invalid UTF-8", "hello\xff", false},
		{"replacement character", "\ufffd", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := validation.ValidateConversationMessageText(tt.text)
			if tt.valid && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !tt.valid && !errors.Is(err, validation.ErrInvalidConversationMessageText) {
				t.Fatalf("error = %v, want invalid message text", err)
			}
		})
	}
}

func TestValidateClientMessageID(t *testing.T) {
	const valid = "0c9346c6-bc87-4a2d-b813-22c4110d3a14"
	for _, tt := range []struct {
		name  string
		id    string
		valid bool
	}{
		{"UUID v4", valid, true},
		{"uppercase", strings.ToUpper(valid), true},
		{"variant 8", "00000000-0000-4000-8000-000000000000", true},
		{"variant 9", "00000000-0000-4000-9000-000000000000", true},
		{"variant a", "00000000-0000-4000-a000-000000000000", true},
		{"empty", "", false},
		{"nil UUID", "00000000-0000-0000-0000-000000000000", false},
		{"wrong version", "0c9346c6-bc87-7a2d-b813-22c4110d3a14", false},
		{"wrong variant", "0c9346c6-bc87-4a2d-c813-22c4110d3a14", false},
		{"missing hyphen", strings.ReplaceAll(valid, "-", ""), false},
		{"invalid hex", "0g9346c6-bc87-4a2d-b813-22c4110d3a14", false},
		{"truncated", valid[:len(valid)-1], false},
		{"surrounding spaces", " " + valid + " ", false},
		{"trailing newline", valid + "\n", false},
		{"URN prefix", "urn:uuid:" + valid, false},
		{"braces", "{" + valid + "}", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := validation.ValidateClientMessageID(tt.id)
			if tt.valid && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !tt.valid && !errors.Is(err, validation.ErrInvalidClientMessageID) {
				t.Fatalf("error = %v, want invalid client message ID", err)
			}
		})
	}
}

func TestValidateMessageSearchQuery(t *testing.T) {
	for _, tt := range []struct {
		name  string
		query string
		valid bool
	}{
		{"empty", "", false},
		{"whitespace", " \t\n\u00a0", false},
		{"too short after trimming", "  да  ", false},
		{"minimum length", "  мир  ", true},
		{"Unicode query", "👋你好", true},
		{"internal whitespace", "a b", true},
		{"literal special characters", `%_\`, true},
		{"maximum length", "  " + strings.Repeat("я", 100) + "  ", true},
		{"over maximum length", strings.Repeat("я", 101), false},
		{"null", "hello\x00world", false},
		{"invalid UTF-8", "hello\xff", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := validation.ValidateMessageSearchQuery(tt.query)
			if tt.valid && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !tt.valid && !errors.Is(err, validation.ErrInvalidMessageSearchQuery) {
				t.Fatalf("error = %v, want invalid message search query", err)
			}
		})
	}
}
