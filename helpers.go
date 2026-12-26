package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/navidrome/navidrome/plugins/pdk/go/host"
	"github.com/navidrome/navidrome/plugins/pdk/go/metadata"
	"github.com/navidrome/navidrome/plugins/pdk/go/pdk"
)

// getAPIEndpoints returns the configured Netease Cloud Music API base URLs.
// The config value holds one URL per line; blank lines are skipped and
// trailing slashes are stripped so endpoints can be joined with paths directly.
// Returns nil when nothing is configured — the plugin has no built-in default
// endpoint and must be configured after installation.
func getAPIEndpoints() []string {
	val, exists := host.ConfigGet(configAPIEndpoints)
	if !exists || strings.TrimSpace(val) == "" {
		return nil
	}
	parts := strings.Split(val, "\n")
	endpoints := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimRight(strings.TrimSpace(p), "/")
		if p == "" || slices.Contains(endpoints, p) {
			continue
		}
		u, err := url.Parse(p)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil || strings.ContainsAny(p, "?#") {
			pdk.Log(pdk.LogWarn, "ignoring invalid API base URL: use http(s) without credentials, query or fragment")
			continue
		}
		endpoints = append(endpoints, p)
	}
	return endpoints
}

var errNoSecureEndpoint = errors.New("MUSIC_U requires an HTTPS or loopback API endpoint")

var errNoAPIEndpoint = errors.New("api_endpoints not configured: set at least one API endpoint in the plugin settings")

// retryableAPICodes are Netease API-level codes worth retrying on another
// mirror: rate limiting is enforced per source IP, so a mirror returning one
// of these may be throttled while another is not.
var retryableAPICodes = map[int]bool{
	405: true, // frequency limit
	429: true, // too many requests
	460: true, // operation too frequent ("cheating")
	462: true, // temporarily unavailable due to frequency
}

// shuffledAPIEndpoints returns all configured endpoints in random order, so
// load is spread across mirrors while apiGet can fall through to the next one
// on failure. Returns nil when no endpoint is configured.
func shuffledAPIEndpoints() []string {
	endpoints := getAPIEndpoints()
	rand.Shuffle(len(endpoints), func(i, j int) { endpoints[i], endpoints[j] = endpoints[j], endpoints[i] })
	return endpoints
}

// getMusicU returns the configured Netease MUSIC_U cookie value, or "" when
// not set. Endpoints that require login (e.g. /simi/artist) only work when
// this is configured.
func getMusicU() string {
	val, exists := host.ConfigGet(configMusicU)
	if !exists {
		return ""
	}
	return strings.TrimSpace(val)
}

// maxEndpointAttempts caps how many mirrors a single apiGet call may hit:
// the random first pick plus ONE fallback. Bounds worst-case latency at
// 2 × httpTimeoutMs when mirrors are down or rate-limited.
const maxEndpointAttempts = 2

// apiGet fetches a Netease Cloud Music API path (e.g. "/artist/detail?id=123")
// from the configured endpoints and unmarshals the JSON body into target.
// Up to maxEndpointAttempts mirrors are tried in random order: when a mirror
// is unreachable (transport error or non-200 HTTP status) or rate-limited
// (API code in retryableAPICodes) ONE other mirror is tried, and an error is
// returned when the attempt budget is exhausted.
func apiGet[T any](path string, target *T) error {
	return apiRequest(path, target, "")
}

func apiRequest[T any](path string, target *T, musicU string) error {
	endpoints := shuffledAPIEndpoints()
	if len(endpoints) == 0 {
		pdk.Log(pdk.LogWarn, "api_endpoints not configured: set at least one API endpoint in the plugin settings")
		return errNoAPIEndpoint
	}
	if strings.ContainsAny(musicU, ";\r\n") {
		return errors.New("invalid MUSIC_U: supply only the cookie value")
	}
	total := len(endpoints)
	if musicU != "" {
		endpoints = slices.DeleteFunc(endpoints, func(ep string) bool {
			u, _ := url.Parse(ep)
			return u.Scheme != "https" && u.Hostname() != "127.0.0.1" && u.Hostname() != "::1"
		})
		if len(endpoints) == 0 {
			return errNoSecureEndpoint
		}
	}

	plan := planMirrors(endpoints, time.Now().Unix())
	var lastErr error
	for i, ep := range plan.ready[:min(len(plan.ready), maxEndpointAttempts)] {
		resp, err := httpGet(ep+path, musicU)
		var delay int64
		var cooldown bool
		switch {
		case err != nil:
			// Do not echo host errors: they may contain the URL or headers.
			lastErr = errors.New("request failed, check connectivity and allowed hosts")
			cooldown = true
		case resp.StatusCode == 429:
			delay = retryAfterSeconds(resp.Headers, time.Now())
		case resp.StatusCode != 200:
			lastErr = fmt.Errorf("HTTP status %d", resp.StatusCode)
			cooldown = resp.StatusCode >= 500 || resp.StatusCode == 403
		default:
			var head struct {
				Code int `json:"code"`
			}
			if json.Unmarshal(resp.Body, &head) != nil || head.Code == 0 {
				lastErr = errors.New("missing or invalid response code")
				cooldown = true
				break
			}
			if retryableAPICodes[head.Code] {
				delay = retryAfterSeconds(resp.Headers, time.Now())
				break
			}
			if len(endpoints) > 1 && (head.Code == 403 || head.Code >= 500 && head.Code < 600) {
				lastErr = fmt.Errorf("upstream code %d", head.Code)
				cooldown = true
				break
			}
			var result T
			if json.Unmarshal(resp.Body, &result) != nil {
				lastErr = errors.New("invalid response format")
				cooldown = true
				break
			}
			if len(endpoints) > 1 && head.Code == 200 {
				_ = host.CacheRemove(mirrorKey(ep))
			}
			*target = result
			return nil
		}
		if delay > 0 {
			until := time.Now().Unix() + delay
			plan.limit(until)
			_ = host.CacheSetInt(mirrorKey(ep), until, delay)
			lastErr = errors.New("rate limited")
		} else if cooldown && len(endpoints) > 1 {
			_ = host.CacheSetInt(mirrorKey(ep), 0, mirrorCooldownSeconds)
		}
		pdk.Log(pdk.LogDebug, fmt.Sprintf("attempt %d: %s", i+1, lastErr))
	}
	// An untried, failed, or authentication-ineligible mirror is not evidence
	// that the entire metadata agent is throttled.
	if plan.limited == total {
		return &throttleErr{seconds: max(1, min(maxRetrySeconds, plan.earliest-time.Now().Unix()))}
	}
	if lastErr == nil {
		return errors.New("authenticated mirrors temporarily unavailable")
	}
	return fmt.Errorf("endpoint attempts exhausted: %w", lastErr)
}

// isEnabled checks if a capability is enabled. Defaults to true; "false" disables.
func isEnabled(key string) bool {
	val, exists := host.ConfigGet(key)
	return !exists || val != "false"
}

// isOptInEnabled checks if an opt-in switch is enabled. Defaults to false —
// for toggles whose manifest default is false (artist_exact_match, lyrics):
// they must be explicitly turned on to take effect.
func isOptInEnabled(key string) bool {
	val, exists := host.ConfigGet(key)
	return exists && val == "true"
}

func cacheTTLSeconds(key string) int64 {
	days, exists := host.ConfigGetInt(key)
	if !exists || days <= 0 {
		days = defaultCacheTTL
	}
	return days * 24 * 60 * 60
}

func kvGet(key string, target any) bool {
	data, exists, err := host.KVStoreGet(key)
	if err != nil {
		pdk.Log(pdk.LogWarn, "KVStore read failed")
		return false
	}
	if !exists {
		return false
	}
	if err := json.Unmarshal(data, target); err != nil {
		return false
	}
	return true
}

func kvSet(key string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return host.KVStoreSet(key, data)
}

func kvSetWithTTL(key string, value any, ttlSeconds int64) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return host.KVStoreSetWithTTL(key, data, ttlSeconds)
}

func clampLimit(limit, total int) int {
	if limit <= 0 || limit > total {
		return total
	}
	return limit
}

func httpGet(rawURL, musicU string) (*host.HTTPResponse, error) {
	headers := map[string]string{"User-Agent": userAgent}
	if musicU != "" {
		headers["Cookie"] = "MUSIC_U=" + musicU
	}
	return host.HTTPSend(host.HTTPRequest{
		Method:            "GET",
		URL:               rawURL,
		Headers:           headers,
		NoFollowRedirects: musicU != "",
		TimeoutMs:         httpTimeoutMs,
	})
}

func normalizeName(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

// normalizeText collapses runs of horizontal whitespace (tabs, regular spaces,
// non-breaking and narrow no-break spaces, etc.) within each line into single
// regular spaces, while preserving line breaks so the paragraph structure of
// editorial notes and biographies survives. Leading/trailing blank space is
// trimmed. strings.Fields (which splits on unicode.IsSpace) collapses the
// whitespace per line, and splitting on newlines first keeps the paragraph
// breaks intact.
func normalizeText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lines[i] = strings.Join(strings.Fields(line), " ")
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// resizeImageURL rewrites a Netease image URL (p*.music.126.net) to request a
// specific square size via the `param` query argument (format: {w}y{h}). The
// scheme is forced to https and any existing query string is replaced.
func resizeImageURL(imageURL string, size int) string {
	u, err := url.Parse(imageURL)
	if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http" && u.Scheme != "") {
		return ""
	}
	u.Fragment = ""
	u.Scheme = "https"
	u.RawQuery = fmt.Sprintf("param=%dy%d", size, size)
	return u.String()
}

func buildImageList(baseURL string) []metadata.ImageInfo {
	sizes := []int{1500, 600, 300}
	images := make([]metadata.ImageInfo, 0, len(sizes))
	for _, size := range sizes {
		url := resizeImageURL(baseURL, size)
		if url == "" {
			return nil
		}
		images = append(images, metadata.ImageInfo{
			URL:  url,
			Size: int32(size),
		})
	}
	return images
}
