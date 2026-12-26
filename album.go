package main

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/navidrome/navidrome/plugins/pdk/go/pdk"
)

type neteaseAlbum struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	PicURL string `json:"picUrl"`
}

type neteaseArtistAlbumsResponse struct {
	Code      int            `json:"code"`
	More      *bool          `json:"more,omitempty"`
	HotAlbums []neteaseAlbum `json:"hotAlbums"`
}

type neteaseAlbumDetailResponse struct {
	Code  int `json:"code"`
	Album struct {
		ID          int64  `json:"id"`
		Name        string `json:"name"`
		PicURL      string `json:"picUrl"`
		Description string `json:"description"`
	} `json:"album"`
}

type cachedAlbumMatch struct {
	AlbumID    int64  `json:"albumId,omitempty"`
	ArtworkURL string `json:"artworkUrl,omitempty"`
}

type cachedAlbumInfo struct {
	URL         string `json:"url,omitempty"`
	Description string `json:"description"`
}

var baseNameDelimiters = []string{" (", " [", " - ", ": ", "（", "【"}

func extractBaseName(normalized string) string {
	for _, delim := range baseNameDelimiters {
		if idx := strings.Index(normalized, delim); idx > 0 {
			normalized = normalized[:idx]
		}
	}
	return strings.TrimSpace(normalized)
}

// Keep only the best fallback while scanning. A later exact title always wins.
type albumMatcher struct {
	title, base string
	best        *neteaseAlbum
	baseMatched bool
}

func newAlbumMatcher(name string) albumMatcher {
	title := normalizeName(name)
	return albumMatcher{title: title, base: extractBaseName(title)}
}

func (m *albumMatcher) consider(a neteaseAlbum) bool {
	title := normalizeName(a.Name)
	if title == m.title {
		m.best = &a
		return true
	}
	if m.baseMatched {
		return false
	}
	base := extractBaseName(title)
	if base == m.base {
		m.best = &a
		m.baseMatched = true
	} else if m.best == nil && utf8.RuneCountInString(m.base) >= 4 && utf8.RuneCountInString(base) >= 4 &&
		(strings.Contains(base, m.base) || strings.Contains(m.base, base)) {
		m.best = &a
	}
	return false
}

// readCachedAlbumMatch returns the cached album match for cacheKey. The second
// return value reports whether a usable entry exists: a zero entry means
// "known to not exist" (negative cache), while a legacy entry lacking the
// album ID is treated as a miss so it gets refreshed.
func readCachedAlbumMatch(cacheKey string) (*cachedAlbumMatch, bool) {
	var cached cachedAlbumMatch
	if !kvGet(cacheKey, &cached) {
		return nil, false
	}
	if cached.AlbumID == 0 && cached.ArtworkURL == "" {
		pdk.Log(pdk.LogDebug, "album negative cache hit")
		return nil, true
	}
	if cached.AlbumID != 0 {
		pdk.Log(pdk.LogDebug, "album cache hit")
		return &cached, true
	}
	pdk.Log(pdk.LogDebug, "album cache entry missing ID, refreshing")
	return nil, false
}

// Both album caches can satisfy requests without resolving the artist.
func albumCacheKey(kind, artist, album string) string {
	if getArtistOverridesPath() != "" {
		if id, ok := artistOverrideCache.get(normalizeName(artist)); ok {
			return fmt.Sprintf("%s_manual:%d:%s", kind, id, normalizeName(album))
		}
	}
	if isOptInEnabled(configArtistExactMatch) {
		kind += "_exact"
	}
	return kind + ":" + normalizeName(artist) + ":" + normalizeName(album)
}

func resolveAlbumMatch(albumName, artistName string) (*cachedAlbumMatch, error) {
	normalizedAlbum := normalizeName(albumName)
	normalizedArtist := normalizeName(artistName)
	if normalizedAlbum == "" {
		return nil, errors.New("empty album name")
	}
	if normalizedArtist == "" {
		return nil, errors.New("empty artist name")
	}

	// Check cache
	cacheKey := albumCacheKey("album", normalizedArtist, normalizedAlbum)
	if match, ok := readCachedAlbumMatch(cacheKey); ok {
		return match, nil
	}

	// Resolve artist ID first
	artistID, err := resolveArtistID(artistName)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve artist for album lookup: %w", err)
	}
	if artistID == 0 {
		pdk.Log(pdk.LogDebug, "artist not found for album lookup")
		return nil, nil
	}

	bestMatch, err := searchArtistAlbums(artistID, albumName)
	if err != nil {
		return nil, err
	}

	if bestMatch == nil || (bestMatch.PicURL == "" && bestMatch.ID == 0) {
		pdk.Log(pdk.LogDebug, "no matching album found")
		if err := kvSetWithTTL(cacheKey, cachedAlbumMatch{}, negativeCacheTTLSeconds); err != nil {
			pdk.Log(pdk.LogWarn, "failed to cache negative album result: "+err.Error())
		}
		return nil, nil
	}

	match := &cachedAlbumMatch{
		AlbumID:    bestMatch.ID,
		ArtworkURL: bestMatch.PicURL,
	}

	// Cache with standard TTL
	ttl := cacheTTLSeconds(configCacheTTLDays)
	if err := kvSetWithTTL(cacheKey, match, ttl); err != nil {
		pdk.Log(pdk.LogWarn, "failed to cache album match: "+err.Error())
	}

	return match, nil
}

// A later page can contain an exact match even if an earlier one
// contains a deluxe edition. Never negative-cache an incomplete scan.
func searchArtistAlbums(id int64, name string) (*neteaseAlbum, error) {
	const pageSize, maxPages = 200, 10
	matcher := newAlbumMatcher(name)
	seen := map[int64]bool{}
	offset := 0
	for page := 0; page < maxPages; page++ {
		path := fmt.Sprintf("/artist/album?id=%d&limit=%d", id, pageSize)
		if offset > 0 {
			path += fmt.Sprintf("&offset=%d", offset)
		}
		var resp neteaseArtistAlbumsResponse
		if err := apiGet(path, &resp); err != nil {
			return nil, fmt.Errorf("artist albums offset %d: %w", offset, err)
		}
		if resp.Code != 200 {
			return nil, fmt.Errorf("artist albums offset %d returned code %d", offset, resp.Code)
		}
		before := len(seen)
		for _, a := range resp.HotAlbums {
			if a.ID <= 0 && a.PicURL == "" {
				continue
			}
			seen[a.ID] = true
			if matcher.consider(a) {
				return matcher.best, nil
			}
		}
		n := len(resp.HotAlbums)
		more := n == pageSize
		if resp.More != nil {
			more = *resp.More
		}
		if !more {
			return matcher.best, nil
		}
		if len(seen) == before {
			return nil, fmt.Errorf("artist albums pagination stalled at offset %d", offset)
		}
		offset += n
	}
	return nil, fmt.Errorf("artist album search exceeded %d pages", maxPages)
}

// fetchAlbumDescription returns the editorial description of an album. The
// second return value reports whether the fetch succeeded, so the caller can
// distinguish "no description" (cacheable) from "fetch failed" (retry later).
func fetchAlbumDescription(albumID int64) (string, bool) {
	path := fmt.Sprintf("/album?id=%d", albumID)

	var albumResp neteaseAlbumDetailResponse
	if err := apiGet(path, &albumResp); err != nil {
		pdk.Log(pdk.LogWarn, fmt.Sprintf("failed to fetch album %d: %s", albumID, err.Error()))
		return "", false
	}
	if albumResp.Code != 200 {
		pdk.Log(pdk.LogWarn, fmt.Sprintf("album detail returned code %d for album %d", albumResp.Code, albumID))
		return "", false
	}

	return normalizeText(albumResp.Album.Description), true
}
