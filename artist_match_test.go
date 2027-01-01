package main

import (
	"strings"

	"github.com/navidrome/navidrome/plugins/pdk/go/host"
	"github.com/navidrome/navidrome/plugins/pdk/go/metadata"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/stretchr/testify/mock"
)

var _ = Describe("artist matching and migration", func() {
	It("prefers canonical names over aliases and treats ambiguous aliases as misses", func() {
		artists := []neteaseArtist{{ID: 1, Name: "A", Alias: []string{"B"}}, {ID: 2, Name: "C", TransNames: []string{"b"}}}
		for _, mode := range []string{"smart", "fuzzy", "exact"} {
			a, _ := findBestArtistMatch("B", artists, mode)
			Expect(a).To(BeNil())
		}
		artists = append(artists, neteaseArtist{ID: 3, Name: "B"})
		a, how := findBestArtistMatch("b", artists, "smart")
		Expect(a.ID).To(Equal(int64(3)))
		Expect(how).To(Equal("exact"))
	})

	It("accepts unique aliases only outside exact mode and rejects duplicate canonical names", func() {
		artists := []neteaseArtist{{ID: 7, Name: "Alpha", Alias: []string{"A"}}}
		a, how := findBestArtistMatch("A", artists, "smart")
		Expect(a.ID).To(Equal(int64(7)))
		Expect(how).To(Equal("alias"))
		a, _ = findBestArtistMatch("A", artists, "exact")
		Expect(a).To(BeNil())
		artists = append(artists, neteaseArtist{ID: 9, Name: "alpha"})
		a, _ = findBestArtistMatch("Alpha", artists, "fuzzy")
		Expect(a).To(BeNil())
	})

	It("matches full-width ASCII and spacing without stripping name punctuation", func() {
		artists := []neteaseArtist{{ID: 9, Name: "Ａ　 Ｂ!"}}
		a, method := findBestArtistMatch("a b！", artists, "smart")
		Expect(a).NotTo(BeNil())
		Expect(method).To(Equal("normalized"))
		a, _ = findBestArtistMatch("a b!", artists, "exact")
		Expect(a).To(BeNil())
		a, _ = findBestArtistMatch("a b", artists, "smart")
		Expect(a).To(BeNil())
	})

	It("does not guess a member for a joint credit, even in fuzzy mode", func() {
		for _, q := range []string{"A&B", "Ａ＆Ｂ", "A、B", "A feat. B", "A x B", "A；B", "A • B", "A / B", "A, B", "A feat.B"} {
			a, _ := findBestArtistMatch(q, []neteaseArtist{{ID: 1, Name: "A"}}, "fuzzy")
			Expect(a).To(BeNil(), q)
		}
		a, _ := findBestArtistMatch("A&B", []neteaseArtist{{ID: 1, Name: "A&B"}}, "smart")
		Expect(a).NotTo(BeNil())
	})

	It("ignores an old permanent first-hit ID and caches the translated name", func() {
		mockAPIConfig()
		host.KVStoreMock.On("Get", "artist:alpha").Return([]byte(`{"artistId":2}`), true, nil)
		mockHTTPJSON("/search?", map[string]any{"code": 200, "result": map[string]any{"artists": []any{
			map[string]any{"name": "A", "id": 2}, map[string]any{"name": "B", "id": 3, "transNames": []string{"Alpha"}},
		}}})
		want := cachedArtistID{Mode: "smart", Version: artistMatchVersion, MatchedName: "B", Method: "alias", ArtistID: 3}
		host.KVStoreMock.On("Set", "artist:alpha", mustMarshal(want)).Return(nil).Once()
		id, err := resolveArtistID("Alpha")
		Expect(err).NotTo(HaveOccurred())
		Expect(id).To(Equal(int64(3)))
		host.KVStoreMock.AssertCalled(GinkgoT(), "Set", "artist:alpha", mustMarshal(want))
	})

	It("does not carry fuzzy guesses into smart mode", func() {
		mockAPIConfig()
		old := cachedArtistID{Mode: "fuzzy", Version: artistMatchVersion, ArtistID: 1, Method: "fallback"}
		host.KVStoreMock.On("Get", "artist:b").Return(mustMarshal(old), true, nil)
		resp := neteaseArtistSearchResponse{Code: 200}
		resp.Result.Artists = []neteaseArtist{{ID: 1, Name: "A"}}
		mockHTTPJSON("/search?", resp)
		host.KVStoreMock.On("SetWithTTL", "artist:b", mustMarshal(cachedArtistID{Mode: "smart", Version: artistMatchVersion}), int64(7200)).Return(nil)
		id, err := resolveArtistID("B")
		Expect(err).NotTo(HaveOccurred())
		Expect(id).To(BeZero())
	})

	It("honors the configured exact mode even when a unique alias exists", func() {
		host.ConfigMock.On("Get", configArtistMatchMode).Return("exact", true)
		mockArtistMatchConfig()
		Expect(artistMatchMode()).To(Equal("exact"))
		Expect(albumCacheKey("album_info", "Alpha", "B")).To(Equal("album_info_exact:alpha:b"))
	})

	It("keeps a corrected fuzzy artist ID separate from a stale album", func() {
		host.ConfigMock.On("Get", configArtistMatchMode).Return("fuzzy", true)
		mockArtistMatchConfig()
		for _, id := range []int64{4, 5} {
			host.KVStoreMock.On("Get", "artist:a").Return(mustMarshal(cachedArtistID{ArtistID: id, Mode: "fuzzy", Version: artistMatchVersion}), true, nil).Once()
		}
		Expect(albumCacheKey("album_info", "A", "B")).To(Equal("album_info_fuzzy:4:b"))
		Expect(albumCacheKey("album_info", "A", "B")).To(Equal("album_info_fuzzy:5:b"))
	})

	It("bounds fuzzy fallback lifetime", func() {
		host.ConfigMock.On("Get", configArtistMatchMode).Return("fuzzy", true)
		mockAPIConfig()
		host.KVStoreMock.On("Get", "artist:a").Return([]byte(nil), false, nil)
		resp := neteaseArtistSearchResponse{Code: 200}
		resp.Result.Artists = []neteaseArtist{{Name: "B", ID: 4}, {Name: "C", ID: 5}}
		mockHTTPJSON("/search?", resp)
		want := cachedArtistID{ArtistID: 4, Mode: "fuzzy", Version: artistMatchVersion, Method: "fallback", MatchedName: "B"}
		host.KVStoreMock.On("SetWithTTL", "artist:a", mustMarshal(want), int64(7200)).Return(nil)
		id, err := resolveArtistID("A")
		Expect(err).NotTo(HaveOccurred())
		Expect(id).To(Equal(int64(4)))
		host.KVStoreMock.AssertCalled(GinkgoT(), "SetWithTTL", "artist:a", mustMarshal(want), int64(7200))
	})

	It("skips LRC, multi-line and oversized tags before touching KVStore or HTTP", func() {
		mockArtistMatchConfig()
		for _, q := range []string{"[00:03.90]text", "[AR:Band]", "A\nB", strings.Repeat("乐", 84), "a\xff"} {
			id, err := resolveArtistID(q)
			Expect(err).NotTo(HaveOccurred())
			Expect(id).To(BeZero())
		}
	})
})

var _ = Describe("artist image selection", func() {
	const placeholder = "https://p1.music.126.net/a/18686200114669622.jpg?param=300y300"
	const defaultCover = "https://p4.music.126.net/art/5639395138885805.jpg?param=1500y1500"
	const cover = "https://p2.music.126.net/art/cover.jpg"
	It("falls back to cover only for missing, invalid or placeholder avatars", func() {
		Expect(artistImageURL(placeholder, cover)).To(Equal(cover))
		Expect(artistImageURL(placeholder, placeholder)).To(BeEmpty())
		Expect(artistImageURL("file:///invalid", cover)).To(Equal(cover))
		Expect(artistImageURL(cover, placeholder)).To(Equal(cover))
		Expect(isPlaceholderImage("https://other.example/18686200114669622.jpg")).To(BeFalse())
		Expect(isPlaceholderImage("https://notmusic.126.net/18686200114669622.jpg")).To(BeFalse())
	})

	It("rejects the default cover in either field on Netease hosts only", func() {
		Expect(artistImageURL(placeholder, defaultCover)).To(BeEmpty())
		Expect(artistImageURL("", defaultCover)).To(BeEmpty())
		Expect(artistImageURL(defaultCover, cover)).To(Equal(cover))
		Expect(isPlaceholderImage("https://other.example/5639395138885805.jpg")).To(BeFalse())
	})

	It("refreshes the old placeholder only for images and keeps the biography", func() {
		setupArtistCache()
		mockAPIConfig()
		cached := cachedArtistPage{ImageURL: placeholder, Biography: "bio"}
		host.KVStoreMock.On("Get", "page:6452").Return(mustMarshal(cached), true, nil)
		agent := neteaseMusicAgent{}
		req := metadata.ArtistRequest{Name: "Taylor Swift"}
		bio, err := agent.GetArtistBiography(req)
		Expect(err).NotTo(HaveOccurred())
		Expect(bio.Biography).To(Equal("bio"))
		resp := neteaseArtistDetailResponse{Code: 200}
		resp.Data.Artist.Avatar = placeholder
		resp.Data.Artist.Cover = cover
		mockHTTPJSON("/artist/detail", resp)
		want := cachedArtistPage{ImageURL: cover, Biography: "bio"}
		host.KVStoreMock.On("SetWithTTL", "page:6452", mustMarshal(want), mock.Anything).Return(nil)
		images, err := agent.GetArtistImages(req)
		Expect(err).NotTo(HaveOccurred())
		Expect(images.Images[0].URL).To(HavePrefix(cover + "?"))
		host.KVStoreMock.AssertCalled(GinkgoT(), "SetWithTTL", "page:6452", mustMarshal(want), mock.Anything)
	})

	It("leaves another provider a chance when both images are placeholders", func() {
		setupArtistCache()
		mockAPIConfig()
		host.KVStoreMock.On("Get", "page:6452").Return([]byte(nil), false, nil)
		resp := neteaseArtistDetailResponse{Code: 200}
		resp.Data.Artist.Avatar = placeholder
		resp.Data.Artist.Cover = defaultCover
		resp.Data.Artist.BriefDesc = "bio"
		mockHTTPJSON("/artist/detail", resp)
		host.KVStoreMock.On("SetWithTTL", "page:6452", mustMarshal(cachedArtistPage{Biography: "bio"}), mock.Anything).Return(nil)
		agent := neteaseMusicAgent{}
		images, err := agent.GetArtistImages(metadata.ArtistRequest{Name: "Taylor Swift"})
		Expect(err).NotTo(HaveOccurred())
		Expect(images).To(BeNil())
	})
})
