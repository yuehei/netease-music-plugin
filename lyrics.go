package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/navidrome/navidrome/plugins/pdk/go/pdk"
)

// errLyricsNotFound signals "no lyrics for this track" to Navidrome, so it
// can fall through to the next configured lyrics agent. The lyrics
// capability returns values (not pointers), so an error is the only way to
// report absence without ending the agent chain.
var errLyricsNotFound = errors.New("lyrics not found")

// metaLine 映射网易云混在 lrc 字段里的 JSON 元信息行,例如:
//
//	{"t":0,"c":[{"tx":"作词: "},{"tx":"宋冬野"}]}
//
// 这类行不是标准 LRC([mm:ss.xx]文本),Navidrome 的解析器会丢弃,
// 导致作词/作曲/编曲等信息丢失。
type metaLine struct {
	T int `json:"t"` // 毫秒时间戳
	C []struct {
		Tx string `json:"tx"` // 文本片段,需按序拼接
	} `json:"c"`
}

// normalizeLrc 清洗网易云 lrc 文本:把混入的 JSON 元信息行转换成标准
// LRC 行([mm:ss.xx]文本),其余行原样保留。这样作词/作曲/编曲信息
// 能被 Navidrome 正常解析显示。
func normalizeLrc(raw string) string {
	if !strings.Contains(raw, `"tx"`) {
		return raw // 无 JSON 行,快速返回
	}

	lines := strings.Split(raw, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "{") && strings.Contains(trimmed, `"tx"`) {
			if converted, ok := convertMetaLine(trimmed); ok {
				out = append(out, converted)
				continue
			}
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// convertMetaLine 把单行 JSON 元信息转成标准 LRC 行,失败时返回 false。
func convertMetaLine(line string) (string, bool) {
	var m metaLine
	if err := json.Unmarshal([]byte(line), &m); err != nil {
		return "", false
	}
	var sb strings.Builder
	for _, frag := range m.C {
		sb.WriteString(frag.Tx)
	}
	text := strings.TrimSpace(sb.String())
	if text == "" {
		return "", false
	}
	return formatLrcTimestamp(m.T) + text, true
}

// formatLrcTimestamp 把毫秒转成 LRC 时间标签 [mm:ss.xx]。
func formatLrcTimestamp(ms int) string {
	if ms < 0 {
		ms = 0
	}
	minutes := ms / 60000
	seconds := (ms % 60000) / 1000
	centis := (ms % 1000) / 10
	return fmt.Sprintf("[%02d:%02d.%02d]", minutes, seconds, centis)
}

// Match each optional track to the original timestamps. A repeated chorus
// can have several timestamps on a single line in any of the tracks.
func mergeLrcByTimeline(original string, extras ...string) string {
	original = normalizeLrcNewlines(original)
	var tracks []map[int64]string
	for _, extra := range extras {
		if extra == "" {
			continue
		}
		if t := translationByTimestamp(normalizeLrcNewlines(extra)); len(t) > 0 {
			tracks = append(tracks, t)
		}
	}
	if len(tracks) == 0 {
		return original
	}
	lines := strings.Split(original, "\n")
	for i, line := range lines {
		prefix, text, times := splitLrcTags(line)
		text = strings.TrimSpace(text)
		if text == "" || len(times) == 0 {
			continue
		}
		parts := []string{text}
		for _, track := range tracks {
			for _, ms := range times {
				if part, ok := track[ms]; ok {
					if !slices.Contains(parts, part) {
						parts = append(parts, part)
					}
					break
				}
			}
		}
		if len(parts) > 1 {
			lines[i] = prefix + text + "（" + strings.Join(parts[1:], "）（") + "）"
		}
	}
	return strings.Join(lines, "\n")
}

// normalizeLrcNewlines 把 \r\n 与孤立的 \r 统一为 \n。
func normalizeLrcNewlines(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

// translationByTimestamp 把翻译 LRC 解析为 时间戳(毫秒)→文本 的映射。
// 无时间标签或文本为空的行跳过;同一时间戳取第一行。
func translationByTimestamp(raw string) map[int64]string {
	result := map[int64]string{}
	for _, line := range strings.Split(raw, "\n") {
		_, text, times := splitLrcTags(line)
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		for _, ms := range times {
			if _, dup := result[ms]; !dup {
				result[ms] = text
			}
		}
	}
	return result
}

// lrcTagPattern matches a leading LRC time tag like [mm:ss.xx] / [mm:ss.xxx].
var lrcTagPattern = regexp.MustCompile(`^\[(\d{1,3}):(\d{1,2})(?:[.:](\d{1,3}))?\]`)

// splitLrcTags 拆出 LRC 行开头的全部时间标签。返回标签前缀(原样)、
// 剩余文本、所有时间标签对应的毫秒数。
func splitLrcTags(line string) (prefix, text string, times []int64) {
	rest := line
	for {
		m := lrcTagPattern.FindStringSubmatch(rest)
		if m == nil {
			break
		}
		minutes, _ := strconv.ParseInt(m[1], 10, 64)
		seconds, _ := strconv.ParseInt(m[2], 10, 64)
		var frac int64
		switch len(m[3]) {
		case 1: // .x → 百毫秒
			frac, _ = strconv.ParseInt(m[3], 10, 64)
			frac *= 100
		case 2: // .xx → 厘秒
			frac, _ = strconv.ParseInt(m[3], 10, 64)
			frac *= 10
		case 3: // .xxx → 毫秒
			frac, _ = strconv.ParseInt(m[3], 10, 64)
		}
		times = append(times, minutes*60000+seconds*1000+frac)
		rest = rest[len(m[0]):]
	}
	return line[:len(line)-len(rest)], rest, times
}

// neteaseSongSearchResponse maps /search?type=1 (songs).
type neteaseSongSearchResponse struct {
	Code   int `json:"code"`
	Result struct {
		Songs []neteaseSong `json:"songs"`
	} `json:"result"`
}

type songAlbum struct {
	Name string `json:"name"`
}
type neteaseSong struct {
	Duration int64     `json:"duration"`
	Dt       int64     `json:"dt"`
	Album    songAlbum `json:"album"`
	Al       songAlbum `json:"al"`
	ID       int64     `json:"id"`
	Name     string    `json:"name"`
	// /search returns `artists`; cloudsearch-style payloads use `ar`.
	Artists []struct {
		Name string `json:"name"`
	} `json:"artists"`
	Ar []struct {
		Name string `json:"name"`
	} `json:"ar"`
}

// neteaseLyricResponse maps /lyric/new (fallback: /lyric).
type neteaseLyricResponse struct {
	Code int `json:"code"`
	Lrc  struct {
		Lyric string `json:"lyric"`
	} `json:"lrc"`
	Romalrc struct {
		Lyric string `json:"lyric"`
	} `json:"romalrc"`
	Tlyric struct {
		Lyric string `json:"lyric"`
	} `json:"tlyric"`
}

// firstArtistName returns the lead artist name, tolerating both the
// `artists` and `ar` payload shapes.
func (s *neteaseSong) firstArtistName() string {
	if len(s.Artists) > 0 {
		return s.Artists[0].Name
	}
	if len(s.Ar) > 0 {
		return s.Ar[0].Name
	}
	return ""
}

// cachedSongID stores the resolved Netease song ID for an artist:title pair.
// An empty SongID is a negative entry ("known to not exist").
type cachedSongID struct {
	SongID        int64  `json:"songId"`
	MatchedTitle  string `json:"matchedTitle,omitempty"`
	MatchedArtist string `json:"matchedArtist,omitempty"`
	MatchedAlbum  string `json:"matchedAlbum,omitempty"`
	DurationMS    int64  `json:"durationMs,omitempty"`
}

// cachedLyrics stores the fetched lyric parts for a song. An entry with an
// empty Text is a valid (negative) cache entry. Path records the track's
// library-relative path (from the lyrics request) so external tools can
// write the lyrics back next to the source file.
type cachedLyrics struct {
	Text         string `json:"text,omitempty"`
	Translated   string `json:"translated,omitempty"`
	RomanChecked bool   `json:"romanChecked,omitempty"`
	Romanized    string `json:"romanized,omitempty"`
	Path         string `json:"path,omitempty"`
}

func (q songQuery) resolveSongID() (int64, error) {
	cacheKey := q.cacheKey()
	var cached cachedSongID
	if kvGet(cacheKey, &cached) {
		pdk.Log(pdk.LogDebug, fmt.Sprintf("song cache hit id=%d", cached.SongID))
		return cached.SongID, nil
	}

	keywords := strings.TrimSpace(q.artist + " " + q.title)
	path := fmt.Sprintf("/search?keywords=%s&type=1&limit=5", url.QueryEscape(keywords))

	var searchResp neteaseSongSearchResponse
	if err := apiGet(path, &searchResp); err != nil {
		return 0, fmt.Errorf("Netease song search: %w", err)
	}
	if searchResp.Code != 200 {
		return 0, fmt.Errorf("song search returned code %d", searchResp.Code)
	}

	song := q.pick(searchResp.Result.Songs)
	if song == nil {
		pdk.Log(pdk.LogDebug, "no song found")
		if err := kvSetWithTTL(cacheKey, cachedSongID{}, negativeCacheTTLSeconds); err != nil {
			pdk.Log(pdk.LogWarn, "failed to cache negative song result")
		}
		return 0, nil
	}

	entry := cachedSongID{
		SongID: song.ID, MatchedTitle: song.Name, MatchedArtist: song.firstArtistName(),
		MatchedAlbum: song.albumName(), DurationMS: song.durationMS(),
	}
	if err := kvSetWithTTL(cacheKey, entry, cacheTTLSeconds(configLyricsCacheTTLDays)); err != nil {
		pdk.Log(pdk.LogWarn, "failed to cache song ID")
	} else {
		pdk.Log(pdk.LogDebug, fmt.Sprintf("cached song ID: %d", song.ID))
	}
	return song.ID, nil
}

// fetchLyrics returns the song's lyrics (and Chinese translation when
// available) from /lyric/new, falling back to the classic /lyric endpoint
// for older NeteaseCloudMusicApi deployments. Results (including "no
// lyrics") are cached with the configured lyrics TTL. trackPath (the
// library-relative path of the requesting track, when available) is recorded
// in the cache so external tools can write the lyrics back to the source file.
func fetchLyrics(songID int64, trackPath string, needRoman bool) (*cachedLyrics, error) {
	cacheKey := fmt.Sprintf("lyrics:%d", songID)

	var cached cachedLyrics
	hit := kvGet(cacheKey, &cached)
	if hit && (!needRoman || cached.RomanChecked || cached.Romanized != "" || cached.Text == "") {
		pdk.Log(pdk.LogDebug, "lyrics cache hit")
		return &cached, nil
	}

	if hit && trackPath == "" {
		trackPath = cached.Path
	}
	paths := []string{
		fmt.Sprintf("/lyric/new?id=%d", songID),
		fmt.Sprintf("/lyric?id=%d", songID),
	}
	var fetchErr error
	for _, path := range paths {
		var lyricResp neteaseLyricResponse
		if err := apiGet(path, &lyricResp); err != nil {
			var throttle *throttleErr
			if errors.As(err, &throttle) || errors.Is(err, errNoAPIEndpoint) {
				fetchErr = err
				break
			}
			fetchErr = fmt.Errorf("Netease lyrics: %w", err)
			continue
		}
		if lyricResp.Code != 200 {
			fetchErr = fmt.Errorf("lyrics endpoint %s returned code %d", path, lyricResp.Code)
			continue
		}
		if strings.TrimSpace(lyricResp.Lrc.Lyric) == "" {
			continue
		}

		lyrics := &cachedLyrics{
			Text:         normalizeLrc(lyricResp.Lrc.Lyric),
			Translated:   normalizeLrc(lyricResp.Tlyric.Lyric),
			RomanChecked: true,
			Romanized:    normalizeLrc(lyricResp.Romalrc.Lyric),
			Path:         trackPath,
		}
		if err := kvSetWithTTL(cacheKey, lyrics, cacheTTLSeconds(configLyricsCacheTTLDays)); err != nil {
			pdk.Log(pdk.LogWarn, "failed to cache lyrics")
		} else {
			pdk.Log(pdk.LogDebug, fmt.Sprintf("cached lyrics: %s", cacheKey))
		}
		return lyrics, nil
	}

	if hit {
		return &cached, nil
	}
	// Only two successful empty responses establish a cacheable miss.
	if fetchErr != nil {
		return nil, fetchErr
	}
	pdk.Log(pdk.LogDebug, fmt.Sprintf("no lyrics found for song %d", songID))
	if err := kvSetWithTTL(cacheKey, cachedLyrics{}, cacheTTLSeconds(configLyricsCacheTTLDays)); err != nil {
		pdk.Log(pdk.LogWarn, "failed to cache negative lyrics")
	}
	return &cachedLyrics{}, nil
}
