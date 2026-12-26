package main

import (
	"encoding/json"
	"strings"

	"github.com/navidrome/navidrome/plugins/pdk/go/host"
	"github.com/navidrome/navidrome/plugins/pdk/go/lyrics"
	"github.com/stretchr/testify/mock"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("version-aware song lookup", func() {
	q := songQuery{artist: "A", title: "T", album: "Record", durationMS: 240000}
	It("ranks both API shapes without changing artist priority", func() {
		var songs []neteaseSong
		Expect(json.Unmarshal([]byte(`[
 {"name":"T","id":1,"artists":[{"name":"A"}],"duration":280000,"album":{"name":"Live"}},
 {"name":"T","id":2,"ar":[{"name":"A"}],"dt":241000,"al":{"name":"Record (Deluxe)"}},
 {"name":"T","id":3,"artists":[{"name":"AB"}],"duration":240000,"album":{"name":"Record"}}
 ]`), &songs)).To(Succeed())
		Expect(q.pick(songs).ID).To(Equal(int64(2)))
		Expect(q.pick(songs[:1]).ID).To(Equal(int64(1)))
		Expect(q.score(songs[1])).To(Equal(40))
		songs[0].Duration = 0
		songs[1].Dt = 0
		songs[1].Al.Name = ""
		Expect(q.pick(songs).ID).To(Equal(int64(1)))
	})
	It("keeps scores neutral for missing metadata and honors duration thresholds", func() {
		for ms, want := range map[int64]int{0: 0, 242000: 30, 245000: 20, 250000: 10, 270000: 0, 270001: -30} {
			Expect(q.score(neteaseSong{Duration: ms})).To(Equal(want))
		}
		Expect(q.score(neteaseSong{Album: songAlbum{Name: "record"}})).To(Equal(20))
	})
	It("separates album, duration and mode in the cache", func() {
		other := q
		other.album = "Live"
		Expect(q.cacheKey()).NotTo(Equal(other.cacheKey()))
		other = q
		other.durationMS += 1000
		Expect(q.cacheKey()).NotTo(Equal(other.cacheKey()))
		other = q
		other.exact = true
		Expect(q.cacheKey()).NotTo(Equal(other.cacheKey()))
	})
	It("uses the scoped path before album and song rules", func() {
		host.ConfigMock.On("Get", configSongOverrides).Return(`[{"title":"t","artist":"a","id":1},{"title":"T","artist":"A","album":"record","id":2},{"libraryId":2,"path":"t.mp3","id":3}]`, true)
		Expect(q.override("t.mp3", 2)).To(Equal(int64(3)))
		Expect(q.override("t.mp3", 1)).To(Equal(int64(2)))
		other := q
		other.album = ""
		Expect(other.override("", 0)).To(Equal(int64(1)))
	})
	It("bypasses automatic lookup for a manual match and displays cached romanization", func() {
		host.ConfigMock.On("Get", configLyrics).Return("true", true)
		host.ConfigMock.On("Get", configLyricsExactMatch).Return("true", true)
		host.ConfigMock.On("Get", configSongOverrides).Return(`[{"path":"t.mp3","id":42}]`, true)
		host.ConfigMock.On("Get", configLyricsDisplayMode).Return("trilingual", true)
		host.KVStoreMock.On("Get", "lyrics:42").Return(mustMarshal(cachedLyrics{Text: "[00:01]あ", Romanized: "[00:01]a", Translated: "[00:01]啊"}), true, nil)
		agent := neteaseMusicAgent{}
		resp, err := agent.GetLyrics(lyrics.GetLyricsRequest{Track: lyrics.TrackInfo{Title: "T", Path: "t.mp3"}})
		Expect(err).NotTo(HaveOccurred())
		Expect(resp.Lyrics[0].Text).To(Equal("[00:01]あ（a）（啊）"))
	})
	It("refreshes legacy lyrics on demand and caches the romanization", func() {
		mockAPIConfig()
		host.ConfigMock.On("GetInt", configLyricsCacheTTLDays).Return(int64(7), true)
		host.KVStoreMock.On("Get", "lyrics:42").Return(mustMarshal(cachedLyrics{Text: "[00:01]あ"}), true, nil)
		mockHTTPJSON("/lyric/new?", map[string]any{"code": 200, "lrc": map[string]string{"lyric": "[00:01]あ"}, "romalrc": map[string]string{"lyric": "[00:01]a"}})
		host.KVStoreMock.On("SetWithTTL", "lyrics:42", mock.Anything, mock.Anything).Return(nil)
		result, err := fetchLyrics(42, "", true)
		Expect(err).NotTo(HaveOccurred())
		Expect(result.RomanChecked).To(BeTrue())
		Expect(buildLyricsEntries(result, "romanized")[0].Text).To(Equal("[00:01]あ（a）"))
	})
	It("keeps available parts and removes duplicate lines", func() {
		l := cachedLyrics{Text: "[00:01]X", Translated: "[00:01]Y"}
		Expect(buildLyricsEntries(&l, "trilingual")[0].Text).To(Equal("[00:01]X（Y）"))
		l.Romanized = "[00:01.0]Y"
		Expect(buildLyricsEntries(&l, "trilingual")[0].Text).To(Equal("[00:01]X（Y）"))
	})
})

var _ = Describe("mirror recovery and paged albums", func() {
	It("skips unhealthy mirrors and probes one when all are cooling down", func() {
		host.CacheMock.On("Has", "mirror:a").Return(true, nil)
		host.CacheMock.On("Has", "mirror:b").Return(false, nil)
		host.CacheMock.On("Has", "mirror:c").Return(true, nil)
		Expect(healthyEndpoints([]string{"a", "b"})).To(Equal([]string{"b"}))
		Expect(healthyEndpoints([]string{"a", "c"})).To(HaveLen(1))
	})
	It("shares a temporary failure and still tries a second mirror", func() {
		host.ConfigMock.On("Get", configAPIEndpoints).Return("https://a\nhttps://b", true)
		host.CacheMock.On("Has", mock.Anything).Return(false, nil)
		host.CacheMock.On("SetInt", mock.Anything, int64(1), int64(60)).Return(nil)
		host.CacheMock.On("Remove", mock.Anything).Return(nil)
		host.HTTPMock.On("Send", mock.Anything).Return(&host.HTTPResponse{StatusCode: 503}, nil).Once()
		host.HTTPMock.On("Send", mock.Anything).Return(&host.HTTPResponse{StatusCode: 200, Body: []byte(`{"code":200}`)}, nil).Once()
		Expect(apiGet("/test", &struct{}{})).To(Succeed())
		host.CacheMock.AssertNumberOfCalls(GinkgoT(), "SetInt", 1)
	})
	It("prefers a later exact album and uses actual page lengths", func() {
		mockAPIConfig()
		host.HTTPMock.On("Send", mock.MatchedBy(func(r host.HTTPRequest) bool { return !strings.Contains(r.URL, "offset=") })).Return(&host.HTTPResponse{StatusCode: 200, Body: []byte(`{"code":200,"more":true,"hotAlbums":[{"id":1,"name":"Record (Deluxe)"}]}`)}, nil).Once()
		mockHTTPJSON("&offset=1", neteaseArtistAlbumsResponse{Code: 200, HotAlbums: []neteaseAlbum{{Name: "Record", ID: 2}}})
		result, err := searchArtistAlbums(42, "Record")
		Expect(err).NotTo(HaveOccurred())
		Expect(result.ID).To(Equal(int64(2)))
	})
	It("stops on repeated pages without caching a miss", func() {
		mockAPIConfig()
		more := true
		mockHTTPJSON("/artist/album", neteaseArtistAlbumsResponse{Code: 200, More: &more, HotAlbums: []neteaseAlbum{{Name: "Other", ID: 2}}})
		_, err := searchArtistAlbums(42, "Record")
		Expect(err).To(HaveOccurred())
		host.HTTPMock.AssertNumberOfCalls(GinkgoT(), "Send", 2)
	})
})
