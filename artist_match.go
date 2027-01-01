package main

import (
	"regexp"
	"strings"

	"github.com/navidrome/navidrome/plugins/pdk/go/host"
)

const (
	artistMatchVersion     = 1
	maxArtistCacheKeyBytes = 256 // Navidrome KVStore counts bytes, not characters.
)

func artistMatchMode() string {
	// Preserve explicit strict matching until the legacy switch is turned off.
	if isOptInEnabled(configArtistExactMatch) {
		return "exact"
	}
	mode, _ := host.ConfigGet(configArtistMatchMode)
	switch mode {
	case "exact", "fuzzy":
		return mode
	default:
		return "smart"
	}
}

var lyricTag = regexp.MustCompile(`(?i)\[(?:\d{1,3}:\d{2}(?:[.:]\d+)?\]|(?:ar|ti|al|by|offset|ver):)`)

func invalidArtistTag(name string) bool {
	return strings.ContainsAny(name, "\r\n\x00\ufffd") || lyricTag.MatchString(name)
}

// Fold full-width ASCII and whitespace while keeping punctuation and full credits.
func artistNameKey(name string) string {
	name = strings.Map(func(r rune) rune {
		if r >= '！' && r <= '～' {
			return r - 0xfee0
		}
		return r
	}, name)
	return strings.ToLower(strings.Join(strings.Fields(name), " "))
}

// Prefer canonical names to normalized names and aliases. Reject ambiguous IDs
// at the best matching tier instead of breaking ties by search order.
func findBestArtistMatch(query string, results []neteaseArtist, mode string) (*neteaseArtist, string) {
	name := normalizeName(query)
	key := artistNameKey(name)
	if key == "" {
		return nil, ""
	}
	for _, method := range []string{"exact", "normalized", "alias"} {
		var match *neteaseArtist
		for i := range results {
			a := &results[i]
			if a.ID <= 0 || strings.TrimSpace(a.Name) == "" {
				continue
			}
			var ok bool
			switch method {
			case "exact":
				ok = normalizeName(a.Name) == name
			case "normalized":
				ok = artistNameKey(a.Name) == key
			case "alias":
				ok = containsArtistName(a.Alias, key) || containsArtistName(a.TransNames, key)
			}
			if !ok {
				continue
			}
			if match != nil && match.ID != a.ID {
				return nil, ""
			}
			match = a
		}
		if match != nil {
			return match, method
		}
		if mode == "exact" {
			break
		}
	}
	// Never guess a single member for a joint credit.
	if mode == "fuzzy" && len(results) > 0 && !jointArtist.MatchString(key) {
		first := &results[0]
		if first.ID > 0 && strings.TrimSpace(first.Name) != "" {
			return first, "fallback"
		}
	}
	return nil, ""
}

var jointArtist = regexp.MustCompile(`[&、;•,/]| (?:feat|ft)(?:\.| )| x `)

func containsArtistName(names []string, key string) bool {
	for _, n := range names {
		if artistNameKey(n) == key {
			return true
		}
	}
	return false
}
