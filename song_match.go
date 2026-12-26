package main

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/navidrome/navidrome/plugins/pdk/go/host"
	"github.com/navidrome/navidrome/plugins/pdk/go/pdk"
)

type songQuery struct {
	artist, title, album string
	durationMS           int64
	exact                bool
}

func (q songQuery) cacheKey() string {
	key := "song:" + normalizeName(q.artist) + ":" + normalizeName(q.title)
	if q.album != "" || q.durationMS > 0 || strings.Contains(q.artist+q.title, ":") {
		// Quote components separately so colons in tags cannot merge different versions.
		key = fmt.Sprintf("song:v2:%q:%q:%q:%d", normalizeName(q.artist), normalizeName(q.title), normalizeName(q.album), (q.durationMS+500)/1000)
	}
	if q.exact {
		key = "exact:" + key
	}
	return key
}

// A path can identify a particular recording even when all its tags are identical.
type songOverride struct {
	Path      string `json:"path"`
	LibraryID int32  `json:"libraryId"`
	Artist    string `json:"artist"`
	Title     string `json:"title"`
	Album     string `json:"album"`
	ID        int64  `json:"id"`
}

func (q songQuery) override(path string, libraryID int32) int64 {
	raw, _ := host.ConfigGet(configSongOverrides)
	if strings.TrimSpace(raw) == "" {
		return 0
	}
	var rules []songOverride
	if err := json.Unmarshal([]byte(raw), &rules); err != nil {
		pdk.Log(pdk.LogWarn, "invalid song_id_overrides: "+err.Error())
		return 0
	}
	var songID, albumID int64
	artist, title, album := normalizeName(q.artist), normalizeName(q.title), normalizeName(q.album)
	for _, r := range rules {
		if r.ID <= 0 || (r.LibraryID != 0 && r.LibraryID != libraryID) {
			continue
		}
		if r.Path != "" {
			if r.Path == path {
				return r.ID
			}
			continue
		}
		if artist == "" || title == "" || normalizeName(r.Title) != title || normalizeName(r.Artist) != artist {
			continue
		}
		if r.Album == "" {
			if songID == 0 {
				songID = r.ID
			}
		} else if albumID == 0 && normalizeName(r.Album) == album {
			albumID = r.ID
		}
	}
	if albumID != 0 {
		return albumID
	}
	return songID
}

func (s neteaseSong) albumName() string {
	if s.Album.Name != "" {
		return s.Album.Name
	}
	return s.Al.Name
}

func (s neteaseSong) durationMS() int64 {
	if s.Duration > 0 {
		return s.Duration
	}
	return s.Dt
}

// Metadata only breaks ties within a title/artist match tier.
func (q songQuery) score(s neteaseSong) int {
	score := 0
	if ms := s.durationMS(); ms > 0 && q.durationMS > 0 {
		delta := math.Abs(float64(ms - q.durationMS))
		switch {
		case delta <= 2000:
			score += 30
		case delta <= 5000:
			score += 20
		case delta <= 10000:
			score += 10
		case delta > 30000:
			score -= 30
		}
	}
	a, b := normalizeName(q.album), normalizeName(s.albumName())
	if a != "" && b != "" {
		if a == b {
			score += 20
		} else if extractBaseName(a) == extractBaseName(b) {
			score += 10
		}
	}
	return score
}

func (q songQuery) pick(songs []neteaseSong) *neteaseSong {
	var best, fallback *neteaseSong
	bestTier, bestScore := 0, 0
	artist := normalizeName(q.artist)
	if q.exact && artist == "" {
		return nil
	}
	for i := range songs {
		s := &songs[i]
		if s.ID <= 0 {
			continue
		}
		if fallback == nil {
			fallback = s
		}
		if !strings.EqualFold(strings.TrimSpace(s.Name), q.title) {
			continue
		}
		lead := normalizeName(s.firstArtistName())
		tier := 2
		if artist != "" && artist != lead {
			if q.exact || lead == "" || (!strings.Contains(artist, lead) && !strings.Contains(lead, artist)) {
				continue
			}
			tier = 1
		}
		score := q.score(*s)
		pdk.Log(pdk.LogDebug, fmt.Sprintf("song candidate id=%d tier=%d score=%d duration_ms=%d", s.ID, tier, score, s.durationMS()))
		if tier > bestTier || (tier == bestTier && score > bestScore) {
			best, bestTier, bestScore = s, tier, score
		}
	}
	if best == nil && !q.exact {
		return fallback
	}
	return best
}
