package service

import (
	"slices"
	"strings"
	"testing"
)

func TestExtractMentionUsernames(t *testing.T) {
	longest := strings.Repeat("a", 32)
	for _, tt := range []struct {
		name string
		text string
		want []string
	}{
		{"empty", "", nil},
		{"plain text", "Привет, Анна!", nil},
		{"whole message", "@Anna", []string{"anna"}},
		{"whitespace and parentheses", "Привет, (@Anna)\n@boris\u00a0@ivan", []string{"anna", "boris", "ivan"}},
		{"quotes and punctuation", "«@anna», “@boris”, \"@ivan\".", []string{"anna", "boris", "ivan"}},
		{"whole username", "@anna_22, @anna", []string{"anna_22", "anna"}},
		{"repeated usernames", "@anna, спроси @boris. И ещё, @ANNA…", []string{"anna", "boris"}},
		{"length limits", "@ab @abc @" + longest + " @" + longest + "a", []string{"abc", longest}},
		{"email and embedded tokens", "mail@anna.ru текст@boris https://example.org/@ivan", nil},
		{"invalid suffixes", "@annaПетрова @boris\u0301 @ivan@example.org @anna５", nil},
		{"invalid marker", "@ @@anna @анна", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := extractMentionUsernames(tt.text)
			if !slices.Equal(got, tt.want) {
				t.Fatalf("extractMentionUsernames(%q) = %q, want %q", tt.text, got, tt.want)
			}
		})
	}
}
