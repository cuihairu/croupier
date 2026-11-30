package model

import (
	"encoding/json"
	"strings"
	"time"

	"gorm.io/gorm"
)

// TermDictionary stores normalized game terminology entries used for aliasing and display hints.
//
// Display is the authoritative store for localized display text (JSON column, keys must be BCP47 locales
// such as "zh-CN"/"en-US", aligned with the spec.LocalizedText contract). The legacy two columns
// display_zh/display_en exist only during migration: MigrateTermDictionaryDisplay backfills old values
// into Display and drops the old columns; afterwards all reads and writes go through Display.
type TermDictionary struct {
	ID        uint              `gorm:"primaryKey"`
	Domain    string            `gorm:"size:32;not null;index:idx_term_domain_key,priority:1;uniqueIndex:uidx_term_domain_alias,priority:1"`
	TermKey   string            `gorm:"size:64;not null;index:idx_term_domain_key,priority:2"`
	Alias     string            `gorm:"size:128;not null;uniqueIndex:uidx_term_domain_alias,priority:2"`
	Display   map[string]string `gorm:"serializer:json"`
	SortOrder int               `gorm:"default:100"`
	CreatedAt time.Time         `gorm:"autoCreateTime"`
	UpdatedAt time.Time         `gorm:"autoUpdateTime"`
	DeletedAt gorm.DeletedAt    `gorm:"index"`
}

func (TermDictionary) TableName() string {
	return "term_dictionary"
}

// NormalizeTermDisplay normalizes localized display text:
//   - keys normalized to canonical BCP47 form (zh/zh_cn -> zh-CN, en -> en-US)
//   - empty values and invalid keys are dropped; output is stable and ordered
func NormalizeTermDisplay(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		norm := NormalizeLocaleKey(k)
		v = strings.TrimSpace(v)
		if norm == "" || v == "" {
			continue
		}
		out[norm] = v
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// marshalTermDisplay serializes into a JSON column value; nil/empty map returns nil.
// json.Marshal on map[string]string always succeeds, the original error return had no failure path, so the signature was tightened.
func marshalTermDisplay(m map[string]string) any {
	if len(m) == 0 {
		return nil
	}
	b, _ := json.Marshal(m)
	return string(b)
}

// UnmarshalTermDisplayText parses JSON column text into a map; empty string/parse failure returns nil.
func UnmarshalTermDisplayText(s string) map[string]string {
	if s == "" {
		return nil
	}
	var m map[string]string
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		return nil
	}
	return m
}

// NormalizeLocaleKey normalizes loose locale spellings to BCP47;
// returns an empty string when unrecognized (caller should drop that key).
func NormalizeLocaleKey(k string) string {
	k = strings.TrimSpace(strings.ReplaceAll(k, "_", "-"))
	if k == "" {
		return ""
	}
	parts := strings.Split(k, "-")
	switch strings.ToLower(parts[0]) {
	case "zh":
		if len(parts) > 1 {
			region := strings.ToUpper(parts[len(parts)-1])
			switch region {
			case "CN", "HANS":
				return "zh-CN"
			case "TW", "HK", "HANT":
				return "zh-TW"
			}
		}
		return "zh-CN"
	case "en":
		return "en-US"
	default:
		// Other languages: canonical case for the language-REGION form.
		lang := strings.ToLower(parts[0])
		if len(parts) > 1 {
			return lang + "-" + strings.ToUpper(parts[len(parts)-1])
		}
		return lang
	}
}
