package generator

import (
	"strings"
	"unicode"
)

// HumanizeKey turns a machine key into a readable title:
//   - splits words on separators (. _ - space);
//   - splits words at camelCase boundaries (lower->upper, letter<->digit, and an
//     upper-case acronym tail followed by a lower-case word, e.g. "HTTPServer" -> "HTTP Server");
//   - capitalizes the first letter of each word and joins them with spaces.
//
// Examples: "player.ban" -> "Player Ban"; "inventory_list" -> "Inventory List";
// "playerId" -> "Player Id". Non-ASCII words (Chinese etc.) are kept verbatim and unaffected.
// Used as the menu/title fallback when a function declares no summary and no term
// dictionary is configured, matching the humanize promise in docs/architecture/ui-generation.md.
func HumanizeKey(key string) string {
	trimmed := strings.Trim(strings.TrimSpace(key), "._-")
	if trimmed == "" {
		return ""
	}
	fields := strings.FieldsFunc(trimmed, func(r rune) bool {
		return r == '.' || r == '_' || r == '-' || r == ' '
	})
	var words []string
	for _, field := range fields {
		words = append(words, splitCamelWord(field)...)
	}
	// FieldsFunc produces no empty fragments, and splitCamelWord's output slices are all non-empty
	// for non-empty input (cut points satisfy start<i<=len), so the empty-word branch was dead code and removed.
	for i, word := range words {
		words[i] = strings.ToUpper(word[:1]) + word[1:]
	}
	return strings.Join(words, " ")
}

func splitCamelWord(word string) []string {
	runes := []rune(word)
	if len(runes) <= 1 {
		return []string{word}
	}
	var out []string
	start := 0
	for i := 1; i < len(runes); i++ {
		prev, cur := runes[i-1], runes[i]
		nextLower := i+1 < len(runes) && unicode.IsLower(runes[i+1])
		boundary := unicode.IsLower(prev) && unicode.IsUpper(cur) || // aB
			unicode.IsDigit(prev) != unicode.IsDigit(cur) || // a1 / 1a
			unicode.IsUpper(prev) && unicode.IsUpper(cur) && nextLower // HTTP S -> HTTP|Server
		if boundary {
			out = append(out, string(runes[start:i]))
			start = i
		}
	}
	return append(out, string(runes[start:]))
}
