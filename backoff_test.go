package main

import (
	"errors"
	"time"

	"github.com/navidrome/navidrome/plugins/pdk/go/host"
	"github.com/navidrome/navidrome/plugins/pdk/go/metadata"
	"github.com/stretchr/testify/mock"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("metadata backoff", func() {
	limited := func(delay string) *host.HTTPResponse {
		return &host.HTTPResponse{StatusCode: 429, Headers: map[string]string{"retry-after": delay}}
	}
	It("parses seconds and dates, caps delays, and rejects invalid hints", func() {
		now := time.Unix(1800000000, 0).UTC()
		for hint, want := range map[string]int64{" 15 ": 15, "7200": 3600, "0": 60, "-1": 60, "bad": 60, now.Add(45 * time.Second).Format("Mon, 02 Jan 2006 15:04:05 GMT"): 45} {
			Expect(retryAfterSeconds(map[string]string{"ReTrY-AfTeR": hint}, now)).To(Equal(want))
		}
	})
	It("propagates throttling through album details instead of caching a partial response", func() {
		mockAPIConfig()
		host.KVStoreMock.On("Get", "album_info_smart:a:b").Return([]byte(nil), false, nil)
		host.KVStoreMock.On("Get", "album_smart:a:b").Return(mustMarshal(cachedAlbumMatch{AlbumID: 42}), true, nil)
		host.HTTPMock.On("Send", mock.Anything).Return(limited("20"), nil).Once()
		resp, err := (&neteaseMusicAgent{}).GetAlbumInfo(metadata.AlbumRequest{Artist: "A", Name: "B"})
		Expect(resp).To(BeNil())
		Expect(err).To(MatchError("agent(retry_later:20)"))
		host.CacheMock.AssertCalled(GinkgoT(), "SetInt", mirrorKey("https://api.example.com"), mock.Anything, int64(20))
	})
	It("does not retry the classic lyric endpoint or cache a miss while throttled", func() {
		mockAPIConfig()
		host.KVStoreMock.On("Get", "lyrics:42").Return([]byte(nil), false, nil)
		host.HTTPMock.On("Send", mock.Anything).Return(limited("30"), nil).Once()
		_, err := fetchLyrics(42, "", false)
		Expect(err).To(MatchError("agent(retry_later:30)"))
	})
	It("respects cached rate limits even for a single endpoint", func() {
		mockAPIConfig()
		host.CacheMock.ExpectedCalls = nil
		host.CacheMock.On("GetInt", mock.Anything).Return(time.Now().Unix()+24, true, nil)
		err := apiGet("/search", &struct{}{})
		var throttle *throttleErr
		Expect(errors.As(err, &throttle)).To(BeTrue())
		Expect(throttle.seconds).To(BeNumerically("~", 24, 1))
	})
	It("selects the earliest retry among HTTP and API throttles", func() {
		host.ConfigMock.On("Get", configAPIEndpoints).Return("https://a\nhttps://b", true)
		host.HTTPMock.On("Send", mock.Anything).Return(limited("70"), nil).Once()
		host.HTTPMock.On("Send", mock.Anything).Return(&host.HTTPResponse{StatusCode: 200, Body: []byte(`{"code":460}`), Headers: map[string]string{"Retry-After": "14"}}, nil).Once()
		Expect(apiGet("/search", &struct{}{})).To(MatchError("agent(retry_later:14)"))
	})
	It("does not park an untried third mirror", func() {
		host.ConfigMock.On("Get", configAPIEndpoints).Return("https://a\nhttps://b\nhttps://c", true)
		host.HTTPMock.On("Send", mock.Anything).Return(limited("70"), nil).Twice()
		Expect(apiGet("/search", &struct{}{})).To(MatchError(ContainSubstring("attempts exhausted")))
	})
	It("does not convert a mixed 403/429 failure into a global rate limit", func() {
		host.ConfigMock.On("Get", configAPIEndpoints).Return("https://a\nhttps://b", true)
		host.HTTPMock.On("Send", mock.Anything).Return(&host.HTTPResponse{StatusCode: 403}, nil).Once()
		host.HTTPMock.On("Send", mock.Anything).Return(limited("20"), nil).Once()
		Expect(apiGet("/search", &struct{}{})).To(MatchError(ContainSubstring("attempts exhausted")))
	})
	It("never sends login cookies over non-loopback HTTP", func() {
		host.ConfigMock.On("Get", configAPIEndpoints).Return("http://a.example.com", true)
		Expect(apiRequest("/simi/artist", &struct{}{}, "test")).To(MatchError(ContainSubstring("HTTPS")))
		Expect(mirrorKey("https://private.example.com/key")).NotTo(ContainSubstring("private"))
	})
})
