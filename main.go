package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/navidrome/navidrome/plugins/pdk/go/host"
	"github.com/navidrome/navidrome/plugins/pdk/go/lyrics"
	"github.com/navidrome/navidrome/plugins/pdk/go/metadata"
	"github.com/navidrome/navidrome/plugins/pdk/go/pdk"
	"github.com/navidrome/navidrome/plugins/pdk/go/types"
)

//go:embed manifest.json
var manifestJSON []byte

// userAgent identifies the plugin to the API endpoints.
var userAgent = "NavidromeNeteaseMusicPlugin/" + pluginVersion()

// pluginVersion reads the version from the embedded manifest, falling back to a
// placeholder if the manifest is missing or malformed.
func pluginVersion() string {
	var m struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(manifestJSON, &m); err != nil || m.Version == "" {
		return "0.0.0"
	}
	return m.Version
}

const (
	neteaseArtistURL        = "https://music.163.com/#/artist?id=%d"
	neteaseAlbumURL         = "https://music.163.com/#/album?id=%d"
	defaultCacheTTL         = 7 // days
	defaultTopSongs         = 10
	httpTimeoutMs           = 10000
	negativeCacheTTLSeconds = 7200 // 2 hours

	// Config keys
	configAPIEndpoints       = "api_endpoints"
	configMusicU             = "music_u"
	configCacheTTLDays       = "cache_ttl_days"
	configLyricsCacheTTLDays = "lyrics_cache_ttl_days"
	configSongOverrides      = "song_id_overrides"
	configLyricsExactMatch   = "lyrics_exact_match"
	configLyricsDisplayMode  = "lyrics_display_mode"
	configArtistMatchMode    = "artist_match_mode"
	configArtistExactMatch   = "artist_exact_match"
	configArtistIDOverride   = "artist_id_overrides"
	configArtistURL          = "enable_artist_url"
	configArtistBiography    = "enable_artist_biography"
	configArtistImages       = "enable_artist_images"
	configSimilarArtists     = "enable_similar_artists"
	configTopSongs           = "enable_top_songs"
	configLyrics             = "enable_lyrics"
	configAlbumImages        = "enable_album_images"
	configAlbumInfo          = "enable_album_info"
)

// Lyrics display modes (lyrics_display_mode).
const (
	displayModeOriginal   = "original" // 原文 + 翻译两条，由客户端选择（默认）
	displayModeRomanized  = "romanized"
	displayModeTrilingual = "trilingual"
	displayModeBilingual  = "bilingual" // 按时间轴合并为一条"原文（译文）"
	displayModeChinese    = "chinese"   // 仅中文翻译
)

// Compile-time interface assertions
var (
	_ metadata.ArtistURLProvider       = (*neteaseMusicAgent)(nil)
	_ metadata.ArtistBiographyProvider = (*neteaseMusicAgent)(nil)
	_ metadata.ArtistImagesProvider    = (*neteaseMusicAgent)(nil)
	_ metadata.SimilarArtistsProvider  = (*neteaseMusicAgent)(nil)
	_ metadata.ArtistTopSongsProvider  = (*neteaseMusicAgent)(nil)
	_ metadata.AlbumImagesProvider     = (*neteaseMusicAgent)(nil)
	_ metadata.AlbumInfoProvider       = (*neteaseMusicAgent)(nil)
	_ lyrics.Lyrics                    = (*neteaseMusicAgent)(nil)
)

func init() {
	metadata.Register(&neteaseMusicAgent{})
	lyrics.Register(&neteaseMusicAgent{})
}

func main() {}

type neteaseMusicAgent struct{}

// GetArtistURL returns the Netease Cloud Music URL for the artist.
func (a *neteaseMusicAgent) GetArtistURL(input metadata.ArtistRequest) (*metadata.ArtistURLResponse, error) {
	if !isEnabled(configArtistURL) {
		return nil, nil
	}
	artistID, err := resolveArtistID(input.Name)
	if err != nil {
		return nil, err
	}
	if artistID == 0 {
		return nil, nil
	}

	return &metadata.ArtistURLResponse{URL: fmt.Sprintf(neteaseArtistURL, artistID)}, nil
}

// GetArtistBiography returns the artist biography from Netease Cloud Music.
func (a *neteaseMusicAgent) GetArtistBiography(input metadata.ArtistRequest) (*metadata.ArtistBiographyResponse, error) {
	if !isEnabled(configArtistBiography) {
		return nil, nil
	}
	artistID, err := resolveArtistID(input.Name)
	if err != nil {
		return nil, err
	}
	if artistID == 0 {
		return nil, nil
	}

	page, err := fetchArtistPage(artistID, false)
	if err != nil {
		return nil, err
	}
	if page == nil || page.Biography == "" {
		pdk.Log(pdk.LogDebug, "no biography found")
		return nil, nil
	}

	return &metadata.ArtistBiographyResponse{Biography: page.Biography}, nil
}

// GetArtistImages returns artist images from Netease Cloud Music in multiple sizes.
func (a *neteaseMusicAgent) GetArtistImages(input metadata.ArtistRequest) (*metadata.ArtistImagesResponse, error) {
	if !isEnabled(configArtistImages) {
		return nil, nil
	}
	artistID, err := resolveArtistID(input.Name)
	if err != nil {
		return nil, err
	}
	if artistID == 0 {
		return nil, nil
	}

	page, err := fetchArtistPage(artistID, true)
	if err != nil {
		return nil, err
	}
	if page == nil || page.ImageURL == "" {
		pdk.Log(pdk.LogDebug, "no artist image found")
		return nil, nil
	}

	images := buildImageList(page.ImageURL)
	if len(images) == 0 {
		return nil, nil
	}
	return &metadata.ArtistImagesResponse{Images: images}, nil
}

// GetSimilarArtists returns similar artists from Netease Cloud Music.
// Requires the MUSIC_U cookie to be configured; degrades gracefully otherwise.
func (a *neteaseMusicAgent) GetSimilarArtists(input metadata.SimilarArtistsRequest) (*metadata.SimilarArtistsResponse, error) {
	musicU := getMusicU()
	if !isEnabled(configSimilarArtists) || musicU == "" {
		return nil, nil
	}
	artistID, err := resolveArtistID(input.Name)
	if err != nil {
		return nil, err
	}
	if artistID == 0 {
		return nil, nil
	}

	similar, err := fetchSimilarArtists(artistID, musicU)
	if err != nil {
		return nil, err
	}
	if len(similar) == 0 {
		pdk.Log(pdk.LogDebug, "no similar artists found")
		return nil, nil
	}

	limit := clampLimit(int(input.Limit), len(similar))

	artists := make([]types.ArtistRef, 0, limit)
	for i := 0; i < limit; i++ {
		artists = append(artists, types.ArtistRef{
			Name: similar[i].Name,
		})
	}

	return &metadata.SimilarArtistsResponse{Artists: artists}, nil
}

// GetArtistTopSongs returns the artist's hot songs via the Netease API.
func (a *neteaseMusicAgent) GetArtistTopSongs(input metadata.TopSongsRequest) (*metadata.TopSongsResponse, error) {
	if !isEnabled(configTopSongs) {
		return nil, nil
	}
	artistID, err := resolveArtistID(input.Name)
	if err != nil {
		return nil, err
	}
	if artistID == 0 {
		return nil, nil
	}

	count := min(int(input.Count), 500)
	if count <= 0 {
		count = defaultTopSongs
	}

	// Check cache
	cacheKey := fmt.Sprintf("topsongs:%d:%d", artistID, count)
	var cached metadata.TopSongsResponse
	if kvGet(cacheKey, &cached) {
		pdk.Log(pdk.LogDebug, "top songs cache hit")
		return &cached, nil
	}

	songs, err := fetchTopSongs(artistID, count)
	if err != nil {
		return nil, err
	}
	if len(songs) == 0 {
		pdk.Log(pdk.LogDebug, "no top songs found")
		return nil, nil
	}

	result := &metadata.TopSongsResponse{Songs: songs}

	// Cache with TTL
	ttl := cacheTTLSeconds(configCacheTTLDays)
	if err := kvSetWithTTL(cacheKey, result, ttl); err != nil {
		pdk.Log(pdk.LogWarn, "failed to cache top songs")
	}

	return result, nil
}

// GetAlbumImages returns album artwork from Netease Cloud Music in multiple sizes.
func (a *neteaseMusicAgent) GetAlbumImages(input metadata.AlbumRequest) (*metadata.AlbumImagesResponse, error) {
	if !isOptInEnabled(configAlbumImages) {
		return nil, nil
	}

	match, err := resolveAlbumMatch(input.Name, input.Artist)
	if err != nil {
		return nil, err
	}
	if match == nil || match.ArtworkURL == "" {
		pdk.Log(pdk.LogDebug, "no album artwork found")
		return nil, nil
	}

	images := buildImageList(match.ArtworkURL)
	if len(images) == 0 {
		return nil, nil
	}
	return &metadata.AlbumImagesResponse{Images: images}, nil
}

// GetAlbumInfo returns the Netease Cloud Music URL and editorial description for an album.
// Uses a dedicated album_info cache (separate from the album-match cache) so that
// a cache hit avoids both the album match KV read and the album detail fetch.
func (a *neteaseMusicAgent) GetAlbumInfo(input metadata.AlbumRequest) (*metadata.AlbumInfoResponse, error) {
	if !isEnabled(configAlbumInfo) {
		return nil, nil
	}

	cacheKey, err := albumCacheKey("album_info", input.Artist, input.Name)
	if err != nil || cacheKey == "" {
		return nil, err
	}
	var cachedInfo cachedAlbumInfo
	if kvGet(cacheKey, &cachedInfo) {
		if cachedInfo.URL == "" {
			return nil, nil
		}
		return &metadata.AlbumInfoResponse{
			Name:        input.Name,
			URL:         cachedInfo.URL,
			Description: cachedInfo.Description,
		}, nil
	}

	match, err := resolveAlbumMatch(input.Name, input.Artist)
	if err != nil {
		return nil, err
	}
	if match == nil || match.AlbumID == 0 {
		return nil, nil
	}

	resp := &metadata.AlbumInfoResponse{
		Name: input.Name,
		URL:  fmt.Sprintf(neteaseAlbumURL, match.AlbumID),
	}

	description, err := fetchAlbumDescription(match.AlbumID)
	if err != nil {
		var throttle *throttleErr
		if errors.As(err, &throttle) {
			return nil, err
		}
		// Fetch failed: return URL but don't cache, so the next call retries.
		return resp, nil
	}

	resp.Description = description
	entry := cachedAlbumInfo{URL: resp.URL, Description: description}
	if err := kvSetWithTTL(cacheKey, entry, cacheTTLSeconds(configCacheTTLDays)); err != nil {
		pdk.Log(pdk.LogWarn, "failed to cache album info")
	}
	return resp, nil
}

// GetLyrics returns the track's lyrics from Netease Cloud Music as LRC text,
// optionally with the Chinese translation, shaped by lyrics_display_mode.
// The song is located by artist:title search and both the song ID and the
// lyrics are cached with the lyrics-specific TTL. When no lyrics exist,
// errLyricsNotFound lets Navidrome fall through to the next lyrics agent.
func (a *neteaseMusicAgent) GetLyrics(input lyrics.GetLyricsRequest) (lyrics.GetLyricsResponse, error) {
	var empty lyrics.GetLyricsResponse
	if !isOptInEnabled(configLyrics) {
		return empty, nil
	}

	title := strings.TrimSpace(input.Track.Title)
	if title == "" {
		return empty, errLyricsNotFound
	}

	exact := isOptInEnabled(configLyricsExactMatch)
	artist := strings.TrimSpace(input.Track.Artist)
	if (exact || artist == "") && len(input.Track.Artists) > 0 {
		if lead := strings.TrimSpace(input.Track.Artists[0].Name); lead != "" {
			artist = lead
		}
	}
	q := songQuery{
		artist: artist, title: title, album: strings.TrimSpace(input.Track.Album),
		durationMS: int64(float64(input.Track.Duration)*1000 + 0.5), exact: exact,
	}
	songID := q.override(input.Track.Path, input.Track.LibraryID)
	if songID > 0 {
		pdk.Log(pdk.LogDebug, fmt.Sprintf("manual song match id=%d", songID))
	} else {
		if exact && artist == "" {
			return empty, errLyricsNotFound
		}
		var err error
		songID, err = q.resolveSongID()
		if err != nil {
			return empty, err
		}
	}
	if songID == 0 {
		return empty, errLyricsNotFound
	}

	mode := getLyricsDisplayMode()
	lyric, err := fetchLyrics(songID, input.Track.Path, mode == displayModeRomanized || mode == displayModeTrilingual)
	if err != nil {
		return empty, err
	}
	if lyric.Text == "" {
		return empty, errLyricsNotFound
	}

	return lyrics.GetLyricsResponse{Lyrics: buildLyricsEntries(lyric, mode)}, nil
}

// getLyricsDisplayMode returns the configured lyrics display mode, defaulting
// to displayModeOriginal when unset or unknown.
func getLyricsDisplayMode() string {
	val, exists := host.ConfigGet(configLyricsDisplayMode)
	if !exists {
		return displayModeOriginal
	}
	switch val {
	case displayModeBilingual, displayModeChinese, displayModeRomanized, displayModeTrilingual:
		return val
	default:
		return displayModeOriginal
	}
}

// buildLyricsEntries shapes the cached lyric parts according to the display
// mode. Bilingual merges original and translation onto one timeline as
// "原文（译文）"; Chinese returns only the translation. Both fall back to the
// default original behavior when no translation exists. The default mode
// sends the original first and the Netease translation (when available) as a
// second lang="zh" entry — the client decides which one to display.
func buildLyricsEntries(lyric *cachedLyrics, mode string) []lyrics.LyricsText {
	switch mode {
	case displayModeRomanized:
		return []lyrics.LyricsText{{Text: mergeLrcByTimeline(lyric.Text, lyric.Romanized)}}
	case displayModeTrilingual:
		return []lyrics.LyricsText{{Text: mergeLrcByTimeline(lyric.Text, lyric.Romanized, lyric.Translated)}}
	case displayModeBilingual:
		if lyric.Translated != "" {
			return []lyrics.LyricsText{{Text: mergeLrcByTimeline(lyric.Text, lyric.Translated)}}
		}
	case displayModeChinese:
		if lyric.Translated != "" {
			return []lyrics.LyricsText{{Text: lyric.Translated}}
		}
	}
	out := []lyrics.LyricsText{{Text: lyric.Text}}
	if lyric.Translated != "" {
		out = append(out, lyrics.LyricsText{Lang: "zh", Text: lyric.Translated})
	}
	return out
}
