package service

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"chat/internal/validation"
)

// extractMentionUsernames возвращает уникальные логины в порядке первого упоминания.
func extractMentionUsernames(text string) []string {
	if strings.IndexByte(text, '@') == -1 {
		return nil
	}

	var usernames []string
	seen := make(map[string]bool)
	var previous rune

	for i, current := range text {
		startsMention := current == '@' && (i == 0 || unicode.IsSpace(previous) || strings.ContainsRune(`([{"'«“„‘`, previous))
		previous = current
		if !startsMention {
			continue
		}

		username := readMentionUsername(text[i+1:])
		if username == "" || seen[username] {
			continue
		}

		seen[username] = true
		usernames = append(usernames, username)
	}

	return usernames
}

func readMentionUsername(text string) string {
	end := 0
	for end < len(text) && isMentionUsernameByte(text[end]) {
		end++
	}

	if end < len(text) {
		next, _ := utf8.DecodeRuneInString(text[end:])
		if next == '@' || unicode.IsLetter(next) || unicode.IsNumber(next) || unicode.IsMark(next) {
			return ""
		}
	}

	username := strings.ToLower(text[:end])
	if err := validation.ValidateUsername(username); err != nil {
		return ""
	}
	return username
}

func isMentionUsernameByte(char byte) bool {
	return char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || char == '_'
}
