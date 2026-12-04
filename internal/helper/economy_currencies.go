package helper

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/cuihairu/croupier/internal/config"
)

// ResolveEconomyCurrenciesPath returns an absolute path to the economy
// currency registry document (same resolution convention as the analytics
// filters document: registry key, then schemas dir, then CWD).
func ResolveEconomyCurrenciesPath(cfg config.Config) string {
	raw := strings.TrimSpace(cfg.Registry.EconomyCurrenciesPath)
	if raw == "" {
		if dir := strings.TrimSpace(cfg.Schemas.Dir); dir != "" {
			raw = filepath.Join(dir, "economy_currencies.json")
		} else {
			raw = "economy_currencies.json"
		}
	}
	if !filepath.IsAbs(raw) {
		if abs, err := filepath.Abs(raw); err == nil {
			raw = abs
		}
	}
	return filepath.Clean(raw)
}

// ReadEconomyCurrenciesFile reads the registry document; a missing file is an
// empty registry (the same convention as the filters document), so an
// unintegrated game simply reports every currency as unregistered.
func ReadEconomyCurrenciesFile(path string) ([]byte, error) {
	if strings.TrimSpace(path) == "" {
		return []byte{}, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return []byte("{\"items\":[]}"), nil
		}
		return nil, err
	}
	return data, nil
}

// Economy currency registry document (DATA-034). The registry is the
// declaration a game ships with its integration (docs/design/
// economy-events-contract.md §4.1): per (gameId, env) currency codes with an
// optional display name and kind. It is declaration data, not analytics
// output — events carrying unregistered codes are excluded from canonical
// economy aggregates and counted as a data-health finding; nothing here
// auto-registers a code seen in the wild.

// EconomyCurrency is one declared game currency.
type EconomyCurrency struct {
	Code        string `json:"code"`
	DisplayName string `json:"displayName,omitempty"`
	Kind        string `json:"kind,omitempty"` // soft / hard (declaration only; aggregation is per currency)
}

// EconomyCurrencyGame binds a currency declaration set to one (gameId, env).
type EconomyCurrencyGame struct {
	GameId     string            `json:"gameId"`
	Env        string            `json:"env,omitempty"`
	Currencies []EconomyCurrency `json:"currencies"`
}

// economyCurrenciesDoc is the file shape: {"items":[...]}.
type economyCurrenciesDoc struct {
	Items []EconomyCurrencyGame `json:"items"`
}

// economyCurrencyCodeRe pins the contract's code format §4.1:
// [a-z][a-z0-9_]{0,31} — lowercase snake_case. A declaration outside the
// format is a configuration error and is reported, not silently accepted.
var economyCurrencyCodeRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)

// ValidEconomyCurrencyCode reports whether code matches the contract format.
func ValidEconomyCurrencyCode(code string) bool {
	return economyCurrencyCodeRe.MatchString(code)
}

// ParseEconomyCurrencies decodes a registry document and indexes it by
// "gameId\x1fenv" → set of declared codes. Declarations with a malformed
// code are skipped and surfaced as an error list so an operator sees the
// ignored entries instead of wondering why a currency stays unregistered.
// A nil env matches the empty-env scope (single-env deployments).
func ParseEconomyCurrencies(data []byte) (map[string]map[string]bool, []string, error) {
	var doc economyCurrenciesDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, nil, fmt.Errorf("economy currencies document: %w", err)
	}
	index := make(map[string]map[string]bool)
	var rejected []string
	for _, game := range doc.Items {
		gameID := strings.TrimSpace(game.GameId)
		if gameID == "" {
			rejected = append(rejected, "<empty gameId>")
			continue
		}
		key := gameID + "\x1f" + strings.TrimSpace(game.Env)
		codes, ok := index[key]
		if !ok {
			codes = make(map[string]bool)
			index[key] = codes
		}
		for _, c := range game.Currencies {
			code := strings.TrimSpace(c.Code)
			if !ValidEconomyCurrencyCode(code) {
				rejected = append(rejected, gameID+"/"+strings.TrimSpace(game.Env)+": "+code)
				continue
			}
			codes[code] = true
		}
	}
	return index, rejected, nil
}

// ResolveEconomyCurrencies returns the declared code set for one (gameID, env).
// An undeclared game/env yields an empty set — per contract §4.1 every code
// then counts as unregistered, and the health findings name what to declare.
func ResolveEconomyCurrencies(index map[string]map[string]bool, gameID, env string) map[string]bool {
	codes, ok := index[gameID+"\x1f"+env]
	if !ok {
		return map[string]bool{}
	}
	return codes
}
