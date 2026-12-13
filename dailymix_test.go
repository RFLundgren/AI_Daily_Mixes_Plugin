package main

import (
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/navidrome/navidrome/plugins/pdk/go/host"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// fakeSource: two scenes. Rock seeds R1,R2 are similar to each other and to
// R3..R6; electronic seeds E1,E2 likewise to E3..E6. Every artist has 10
// top tracks named "<artist>-<n>".
type fakeSource struct{}

func (fakeSource) TopArtists(period string, _ int) ([]extArtist, error) {
	if period == "1month" {
		return []extArtist{{Name: "R1"}, {Name: "E1"}}, nil
	}
	return []extArtist{{Name: "R2"}, {Name: "E2"}, {Name: "R1"}}, nil
}

func (fakeSource) SimilarArtists(a string, _ int) ([]extArtist, error) {
	scene := a[:1]
	var out []extArtist
	for i := 1; i <= 6; i++ {
		n := fmt.Sprintf("%s%d", scene, i)
		if n != a {
			out = append(out, extArtist{Name: n, Match: 1 - float64(i)/10})
		}
	}
	return out, nil
}

func (fakeSource) TopTracks(a string, limit int) ([]extTrack, error) {
	var out []extTrack
	for i := 0; i < min(limit, 10); i++ {
		out = append(out, extTrack{Name: fmt.Sprintf("%s-%d", a, i), Artist: a})
	}
	return out, nil
}

// fakeMatch: you own every track except number 9 of each artist; tracks of
// seed artists have plays, the rest don't.
func fakeMatch(refs []extTrack) ([]*song, error) {
	out := make([]*song, len(refs))
	for i, r := range refs {
		if strings.HasSuffix(r.Name, "-9") {
			continue
		}
		plays := int64(0)
		if r.Artist == "R1" || r.Artist == "R2" || r.Artist == "E1" || r.Artist == "E2" {
			plays = 3
		}
		out[i] = &song{ID: r.Name, Artist: r.Artist, AlbumID: r.Artist + "-album" + r.Name[len(r.Name)-1:], PlayCount: plays}
	}
	return out, nil
}

func fakeSeeds() [][]string {
	a, _ := fakeSource{}.TopArtists("1month", 10)
	b, _ := fakeSource{}.TopArtists("3month", 10)
	return [][]string{extNames(a), extNames(b)}
}

func TestSeedArtistsRoundRobinDedup(t *testing.T) {
	got := seedArtists([]string{"A", "B", "C"}, []string{"b", "D"}, []string{"E"})
	require.Equal(t, []string{"A", "b", "E", "D", "C"}, got)
}

func TestClusterSeedsBySimilarity(t *testing.T) {
	resetMocks()
	src := fakeSource{}
	sim := map[string][]extArtist{}
	seeds := []string{"R1", "E1", "R2", "E2"}
	for _, s := range seeds {
		sim[artistKey(s)], _ = src.SimilarArtists(s, 30)
	}
	require.Equal(t, [][]string{{"R1", "R2"}, {"E1", "E2"}}, clusterSeeds(seeds, sim, 4))
	require.Equal(t, [][]string{{"R1", "R2"}}, clusterSeeds(seeds, sim, 1))
}

func TestBuildDailyMixesAndDiscover(t *testing.T) {
	resetMocks()
	p := dailyMixParams{Count: 4, Size: 20, Spacing: 2, FamiliarShare: 0.5, Prefix: "Mix · ", BuildDaily: true, BuildDiscover: true}
	mixes, err := buildDailyMixes(fakeSource{}, fakeMatch, fakeSeeds(), p, testNow)
	require.NoError(t, err)
	require.Len(t, mixes, 3)
	require.Equal(t, "Mix · Daily Mix 1", mixes[0].Name)
	require.Equal(t, "Mix · Daily Mix 2", mixes[1].Name)
	require.Equal(t, "Mix · Discover", mixes[2].Name)
	require.Contains(t, mixes[0].Description, "R1 and R2")

	for _, m := range mixes[:2] {
		require.Len(t, m.Songs, 20)
		scene := m.Songs[0].Artist[:1]
		seedTracks := 0
		for _, s := range m.Songs {
			require.Equal(t, scene, s.Artist[:1], "a Daily Mix stays in one scene")
			require.False(t, strings.HasSuffix(s.ID, "-9"), "only owned tracks")
			if s.PlayCount > 0 {
				seedTracks++
			}
		}
		require.InDelta(t, 10, seedTracks, 2, "about half from seed artists")
	}
	for _, s := range mixes[2].Songs {
		require.Zero(t, s.PlayCount, "Discover holds only unplayed tracks")
		require.NotContains(t, []string{"R1", "R2", "E1", "E2"}, s.Artist)
	}

	again, _ := buildDailyMixes(fakeSource{}, fakeMatch, fakeSeeds(), p, testNow)
	require.Equal(t, ids(mixes[0].Songs), ids(again[0].Songs), "stable within a day")
}

func TestSameArtist(t *testing.T) {
	require.True(t, sameArtist("Massive Attack", "massive attack"))
	require.True(t, sameArtist("Daft Punk", "Daft Punk feat. Pharrell"))
	require.False(t, sameArtist("Adele", "Metallica"))
}

func TestLastfmCachesResponses(t *testing.T) {
	resetMocks()
	host.KVStoreMock.ExpectedCalls, host.KVStoreMock.Calls = nil, nil
	host.HTTPMock.ExpectedCalls, host.HTTPMock.Calls = nil, nil
	host.KVStoreMock.On("Get", mock.Anything).Return([]byte(nil), false, nil).Once()
	host.HTTPMock.On("Send", mock.MatchedBy(func(r host.HTTPRequest) bool {
		u, _ := url.Parse(r.URL)
		q := u.Query()
		return u.Host == "ws.audioscrobbler.com" && q.Get("method") == "artist.getsimilar" &&
			q.Get("artist") == "Air" && q.Get("api_key") == "k"
	})).Return(&host.HTTPResponse{StatusCode: 200, Body: []byte(
		`{"similarartists":{"artist":[{"name":"Zero 7","match":"0.93"}]}}`)}, nil).Once()
	host.KVStoreMock.On("SetWithTTL", mock.Anything, mock.Anything, int64(lastfmCacheTTL)).Return(nil).Once()

	got, err := lastfm{apiKey: "k", user: "u"}.SimilarArtists("Air", 30)
	require.NoError(t, err)
	require.Equal(t, []extArtist{{Name: "Zero 7", Match: 0.93}}, got)

	// Second call is served from the cache: no HTTP.
	cached := host.KVStoreMock.Calls[len(host.KVStoreMock.Calls)-1].Arguments.Get(1).([]byte)
	host.KVStoreMock.On("Get", mock.Anything).Return(cached, true, nil).Once()
	got, err = lastfm{apiKey: "k", user: "u"}.SimilarArtists("Air", 30)
	require.NoError(t, err)
	require.Len(t, got, 1)
	host.HTTPMock.AssertNumberOfCalls(t, "Send", 1)
}

func TestLastfmReportsAPIError(t *testing.T) {
	resetMocks()
	host.KVStoreMock.ExpectedCalls, host.KVStoreMock.Calls = nil, nil
	host.HTTPMock.ExpectedCalls, host.HTTPMock.Calls = nil, nil
	host.KVStoreMock.On("Get", mock.Anything).Return([]byte(nil), false, nil)
	host.HTTPMock.On("Send", mock.Anything).Return(&host.HTTPResponse{StatusCode: 403, Body: []byte(
		`{"error":10,"message":"Invalid API key"}`)}, nil)
	_, err := lastfm{apiKey: "bad", user: "u"}.TopArtists("1month", 10)
	require.ErrorContains(t, err, "Invalid API key")
}

type flakySource struct{ fakeSource }

func (flakySource) SimilarArtists(a string, n int) ([]extArtist, error) {
	if a == "E1" {
		return nil, fmt.Errorf("The artist you supplied could not be found (error 6)")
	}
	return fakeSource{}.SimilarArtists(a, n)
}

func (flakySource) TopTracks(a string, n int) ([]extTrack, error) {
	if a == "R3" {
		return nil, fmt.Errorf("error 6")
	}
	return fakeSource{}.TopTracks(a, n)
}

func TestOneUnknownArtistDoesNotSinkTheMixes(t *testing.T) {
	resetMocks()
	p := dailyMixParams{Count: 4, Size: 20, Spacing: 2, FamiliarShare: 0.5, Prefix: "Mix · ", BuildDaily: true, BuildDiscover: true}
	mixes, err := buildDailyMixes(flakySource{}, fakeMatch, fakeSeeds(), p, testNow)
	require.NoError(t, err)
	require.NotEmpty(t, mixes)
	require.NotEmpty(t, mixes[0].Songs)
}

func TestDeezerRelatedAndTop(t *testing.T) {
	resetMocks()
	host.KVStoreMock.ExpectedCalls, host.KVStoreMock.Calls = nil, nil
	host.HTTPMock.ExpectedCalls, host.HTTPMock.Calls = nil, nil
	host.KVStoreMock.On("Get", mock.Anything).Return([]byte(nil), false, nil)
	host.KVStoreMock.On("SetWithTTL", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	path := func(p string) func(host.HTTPRequest) bool {
		return func(r host.HTTPRequest) bool { return strings.HasPrefix(r.URL, "https://api.deezer.com"+p) }
	}
	host.HTTPMock.On("Send", mock.MatchedBy(path("/search/artist"))).Return(&host.HTTPResponse{StatusCode: 200, Body: []byte(
		`{"data":[{"id":1,"name":"Air Supply"},{"id":2,"name":"Air"}]}`)}, nil)
	host.HTTPMock.On("Send", mock.MatchedBy(path("/artist/2/related"))).Return(&host.HTTPResponse{StatusCode: 200, Body: []byte(
		`{"data":[{"name":"Zero 7"},{"name":"Röyksopp"}]}`)}, nil)
	host.HTTPMock.On("Send", mock.MatchedBy(path("/artist/2/top"))).Return(&host.HTTPResponse{StatusCode: 200, Body: []byte(
		`{"data":[{"title":"La Femme d'Argent","isrc":"FRZ119800010","artist":{"name":"Air"}}]}`)}, nil)

	sims, err := deezer{}.SimilarArtists("air", 20)
	require.NoError(t, err)
	require.Equal(t, "Zero 7", sims[0].Name, "exact name match picks Air, not Air Supply")
	require.Greater(t, sims[0].Match, sims[1].Match)
	top, err := deezer{}.TopTracks("air", 10)
	require.NoError(t, err)
	require.Equal(t, []extTrack{{Name: "La Femme d'Argent", ISRC: "FRZ119800010", Artist: "Air"}}, top)
}

func TestDeezerErrorInBody(t *testing.T) {
	resetMocks()
	host.KVStoreMock.ExpectedCalls, host.KVStoreMock.Calls = nil, nil
	host.HTTPMock.ExpectedCalls, host.HTTPMock.Calls = nil, nil
	host.KVStoreMock.On("Get", mock.Anything).Return([]byte(nil), false, nil)
	host.HTTPMock.On("Send", mock.Anything).Return(&host.HTTPResponse{StatusCode: 200, Body: []byte(
		`{"error":{"type":"DataException","message":"no data","code":800}}`)}, nil)
	_, err := deezer{}.TopTracks("nobody", 10)
	require.ErrorContains(t, err, "no data")
}

func TestListenBrainzTopArtists(t *testing.T) {
	resetMocks()
	host.KVStoreMock.ExpectedCalls, host.KVStoreMock.Calls = nil, nil
	host.HTTPMock.ExpectedCalls, host.HTTPMock.Calls = nil, nil
	host.KVStoreMock.On("Get", mock.Anything).Return([]byte(nil), false, nil)
	host.KVStoreMock.On("SetWithTTL", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	host.HTTPMock.On("Send", mock.MatchedBy(func(r host.HTTPRequest) bool {
		return r.URL == "https://api.listenbrainz.org/1/stats/user/rich/artists?range=quarter&count=24"
	})).Return(&host.HTTPResponse{StatusCode: 200, Body: []byte(
		`{"payload":{"artists":[{"artist_name":"Massive Attack","artist_mbids":["10adbe5e"]}]}}`)}, nil)
	got, err := listenbrainz{user: "rich"}.TopArtists("3month", maxSeeds)
	require.NoError(t, err)
	require.Equal(t, "Massive Attack", got[0].Name)
}
