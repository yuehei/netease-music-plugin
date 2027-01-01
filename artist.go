package main

import (
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/navidrome/navidrome/plugins/pdk/go/pdk"
	"github.com/navidrome/navidrome/plugins/pdk/go/types"
)

type neteaseArtist struct {
	ID         int64    `json:"id"`
	Name       string   `json:"name"`
	Alias      []string `json:"alias,omitempty"`
	TransNames []string `json:"transNames,omitempty"`
}

type neteaseArtistSearchResponse struct {
	Code   int `json:"code"`
	Result struct {
		Artists []neteaseArtist `json:"artists"`
	} `json:"result"`
}

type neteaseArtistDetailResponse struct {
	Code int `json:"code"`
	Data struct {
		Artist struct {
			ID        int64  `json:"id"`
			Name      string `json:"name"`
			Cover     string `json:"cover"`
			Avatar    string `json:"avatar"`
			BriefDesc string `json:"briefDesc"`
		} `json:"artist"`
	} `json:"data"`
}

type neteaseTopSongResponse struct {
	Code  int `json:"code"`
	Songs []struct {
		Name    string `json:"name"`
		Artists []struct {
			Name string `json:"name"`
		} `json:"ar"`
	} `json:"songs"`
}

type neteaseSimiArtistResponse struct {
	Code    int             `json:"code"`
	Artists []neteaseArtist `json:"artists"`
}

type cachedArtistID struct {
	ArtistID    int64  `json:"artistId"`
	Mode        string `json:"mode,omitempty"`
	Version     int    `json:"version,omitempty"`
	MatchedName string `json:"matchedName,omitempty"`
	Method      string `json:"method,omitempty"`
	Manual      bool   `json:"manual,omitempty"`
}

// cachedArtistPage stores the artist detail fields shared by the biography
// and images capabilities, so one fetch serves both.
type cachedArtistPage struct {
	Biography string `json:"biography,omitempty"`
	ImageURL  string `json:"imageURL,omitempty"`
}

// readCachedArtistID returns the cached resolution for cacheKey. The second
// return value reports whether any cache entry exists — including negative
// entries (ArtistID == 0), which mean "known to not exist", not "missing".
func readCachedArtistID(cacheKey string, mode string, manual bool) (int64, bool) {
	var cached cachedArtistID
	if !kvGet(cacheKey, &cached) || cached.Manual != manual {
		return 0, false
	}
	// Old automatic entries may have permanently cached the first search result.
	if !manual && (cached.Mode != mode || cached.Version != artistMatchVersion) {
		return 0, false
	}
	if cached.ArtistID == 0 {
		pdk.Log(pdk.LogDebug, "artist ID negative cache hit")
		return 0, true
	}
	pdk.Log(pdk.LogDebug, "artist ID cache hit")
	return cached.ArtistID, true
}

// Cross-instance search dedup is NOT attempted: Navidrome creates a new
// wasm instance per plugin call, and its wazero config provides a real wall
// clock but a virtual monotonic clock — time.Sleep advances the virtual
// clock almost instantly (measured: 3s of virtual sleep = 32ms of real
// time), so an instance cannot really wait for a concurrent leader's
// result. Concurrent first resolutions therefore each issue their own
// search (bounded by Navidrome's call concurrency, observed ≤2); the KV
// cache collapses all later calls to a single entry.
func resolveArtistID(artistName string) (int64, error) {
	normalized := normalizeName(artistName)
	if normalized == "" {
		return 0, errors.New("empty artist name")
	}

	// Keep the exporter-compatible key and store the mode and version in the value.
	cacheKey := "artist:" + normalized
	mode := artistMatchMode()

	// Manual overrides take precedence over both the cache (which may hold a
	// wrong ID from an earlier fuzzy match) and search results, and refresh
	// the cache so all capability paths use the corrected ID.
	if id, ok := artistOverrideCache.get(normalized); ok {
		if len(cacheKey) > maxArtistCacheKeyBytes {
			return id, nil
		}
		if cachedID, cached := readCachedArtistID(cacheKey, mode, true); !cached || cachedID != id {
			if err := kvSet(cacheKey, cachedArtistID{Manual: true, ArtistID: id}); err != nil {
				pdk.Log(pdk.LogWarn, "failed to cache override artist ID")
			} else {
				pdk.Log(pdk.LogDebug, fmt.Sprintf("updated artist ID cache from override: %d", id))
			}
		}
		return id, nil
	}

	if len(cacheKey) > maxArtistCacheKeyBytes || invalidArtistTag(normalized) {
		pdk.Log(pdk.LogDebug, "skipping malformed artist tag")
		return 0, nil
	}
	if id, ok := readCachedArtistID(cacheKey, mode, false); ok {
		return id, nil
	}

	// Search Netease API (type=100: artists)
	path := fmt.Sprintf("/search?keywords=%s&type=100&limit=5", url.QueryEscape(strings.TrimSpace(artistName)))

	var searchResp neteaseArtistSearchResponse
	if err := apiGet(path, &searchResp); err != nil {
		return 0, fmt.Errorf("Netease artist search: %w", err)
	}

	if searchResp.Code != 200 {
		// API-level failure (e.g. login required, upstream error): NOT a
		// genuine "not found". Rate-limit codes are already retried across
		// mirrors inside apiGet, so reaching here means a non-retryable
		// code. Return an error without negative-caching, so the next scan
		// retries instead of treating the artist as missing.
		return 0, fmt.Errorf("artist search returned code %d", searchResp.Code)
	}
	match, method := findBestArtistMatch(normalized, searchResp.Result.Artists, mode)
	entry := cachedArtistID{Version: artistMatchVersion, Mode: mode}
	if match != nil {
		entry.ArtistID, entry.MatchedName, entry.Method = match.ID, match.Name, method
	}
	var err error
	if match == nil || method == "fallback" {
		err = kvSetWithTTL(cacheKey, entry, negativeCacheTTLSeconds)
	} else {
		err = kvSet(cacheKey, entry)
	}
	if err != nil {
		pdk.Log(pdk.LogWarn, "failed to cache artist match")
	}
	return entry.ArtistID, nil
}

// Match the default avatar and cover across CDN nodes and resize parameters.
func isPlaceholderImage(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return (host == "music.126.net" || strings.HasSuffix(host, ".music.126.net")) &&
		(strings.HasSuffix(u.Path, "/18686200114669622.jpg") ||
			strings.HasSuffix(u.Path, "/5639395138885805.jpg"))
}

func artistImageURL(avatar, cover string) string {
	for _, raw := range []string{avatar, cover} {
		raw = strings.TrimSpace(raw)
		if raw != "" && !isPlaceholderImage(raw) && resizeImageURL(raw, 1500) != "" {
			return raw
		}
	}
	return ""
}

func fetchArtistPage(artistID int64, needImage bool) (*cachedArtistPage, error) {
	cacheKey := fmt.Sprintf("page:%d", artistID)

	var cached cachedArtistPage
	// Old entries store just one image. Only an image request needs to retry for a cover.
	if kvGet(cacheKey, &cached) {
		if !needImage || cached.ImageURL == "" || artistImageURL(cached.ImageURL, "") != "" {
			pdk.Log(pdk.LogDebug, "page cache hit")
			return &cached, nil
		}
	}

	path := fmt.Sprintf("/artist/detail?id=%d", artistID)

	var detailResp neteaseArtistDetailResponse
	if err := apiGet(path, &detailResp); err != nil {
		return nil, fmt.Errorf("Netease artist detail: %w", err)
	}
	if detailResp.Code != 200 {
		pdk.Log(pdk.LogDebug, fmt.Sprintf("artist detail returned code %d for artist %d", detailResp.Code, artistID))
		return nil, nil
	}

	artist := detailResp.Data.Artist
	page := &cachedArtistPage{
		Biography: normalizeText(artist.BriefDesc),
		ImageURL:  artistImageURL(artist.Avatar, artist.Cover),
	}
	if page.Biography == "" && cached.Biography != "" {
		page.Biography = cached.Biography
	}

	if err := kvSetWithTTL(cacheKey, page, cacheTTLSeconds(configCacheTTLDays)); err != nil {
		pdk.Log(pdk.LogWarn, "failed to cache page data")
	}

	return page, nil
}

// fetchSimilarArtists calls /simi/artist, which requires a logged-in cookie.
// When the API reports "login required" (or any non-200 code), it degrades
// gracefully and returns an empty list.
func fetchSimilarArtists(artistID int64, musicU string) ([]neteaseArtist, error) {
	cacheKey := fmt.Sprintf("simi:%d", artistID)

	var cached []neteaseArtist
	if kvGet(cacheKey, &cached) {
		pdk.Log(pdk.LogDebug, "similar artists cache hit")
		return cached, nil
	}

	path := fmt.Sprintf("/simi/artist?id=%d", artistID)

	var simiResp neteaseSimiArtistResponse
	if err := apiRequest(path, &simiResp, musicU); err != nil {
		if errors.Is(err, errNoSecureEndpoint) {
			pdk.Log(pdk.LogWarn, errNoSecureEndpoint.Error())
			return nil, nil
		}
		return nil, fmt.Errorf("Netease similar artists: %w", err)
	}
	if simiResp.Code != 200 {
		// 301 = login required: MUSIC_U not configured or expired.
		pdk.Log(pdk.LogDebug, fmt.Sprintf("similar artists returned code %d for artist %d (login required?)", simiResp.Code, artistID))
		return nil, nil
	}

	artists := simiResp.Artists
	if artists == nil {
		artists = []neteaseArtist{}
	}
	if err := kvSetWithTTL(cacheKey, artists, cacheTTLSeconds(configCacheTTLDays)); err != nil {
		pdk.Log(pdk.LogWarn, "failed to cache similar artists")
	}

	return artists, nil
}

// fetchTopSongs returns the artist's hot songs (up to ~50) from
// /artist/top/song. Artist names of a track are joined with " / ".
func fetchTopSongs(artistID int64, count int) ([]types.SongRef, error) {
	path := fmt.Sprintf("/artist/top/song?id=%d", artistID)

	var topResp neteaseTopSongResponse
	if err := apiGet(path, &topResp); err != nil {
		return nil, fmt.Errorf("Netease top songs: %w", err)
	}
	if topResp.Code != 200 {
		pdk.Log(pdk.LogDebug, fmt.Sprintf("top songs returned code %d for artist %d", topResp.Code, artistID))
		return nil, nil
	}

	songs := make([]types.SongRef, 0, min(count, len(topResp.Songs)))
	for _, s := range topResp.Songs {
		if len(songs) >= count {
			break
		}
		if s.Name == "" {
			continue
		}
		names := make([]string, 0, len(s.Artists))
		for _, a := range s.Artists {
			names = append(names, a.Name)
		}
		songs = append(songs, types.SongRef{
			Name:   s.Name,
			Artist: strings.Join(names, " / "),
		})
	}
	return songs, nil
}
