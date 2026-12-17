package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/navidrome/navidrome/plugins/pdk/go/host"
	"github.com/navidrome/navidrome/plugins/pdk/go/pdk"
	"github.com/navidrome/navidrome/plugins/pdk/go/types"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func resetMocks() {
	host.ConfigMock.ExpectedCalls, host.ConfigMock.Calls = nil, nil
	host.SubsonicAPIMock.ExpectedCalls, host.SubsonicAPIMock.Calls = nil, nil
	host.ScrobbleRetrieverMock.ExpectedCalls, host.ScrobbleRetrieverMock.Calls = nil, nil
	host.MatcherMock.ExpectedCalls, host.MatcherMock.Calls = nil, nil
	host.TaskMock.ExpectedCalls, host.TaskMock.Calls = nil, nil
	pdk.PDKMock.ExpectedCalls, pdk.PDKMock.Calls = nil, nil
	pdk.PDKMock.On("Log", mock.Anything, mock.Anything).Return().Maybe()
	host.ConfigMock.On("Get", mock.Anything).Return("", false).Maybe()
	host.ConfigMock.On("GetInt", mock.Anything).Return(int64(0), false).Maybe()
}

func endpoint(uri string) string { return strings.SplitN(uri, "?", 2)[0] }

func query(uri string) url.Values {
	q, _ := url.ParseQuery(strings.SplitN(uri, "?", 2)[1])
	return q
}

func onEndpoint(name string) func(string) bool {
	return func(uri string) bool { return endpoint(uri) == name }
}

const ok = `{"subsonic-response":{"status":"ok"}}`

func testCfg() settings {
	return settings{User: "richard", Prefix: "Mix · ", Size: 10, Spacing: 2, SkipRecentDays: 2, FamiliarShare: 0.6}
}

func TestSavePlaylistReplacesExistingInPlace(t *testing.T) {
	resetMocks()
	host.SubsonicAPIMock.On("Call", mock.MatchedBy(onEndpoint("getPlaylists"))).Return(
		`{"subsonic-response":{"status":"ok","playlists":{"playlist":[
			{"id":"p9","name":"Mix · Chill","owner":"someoneelse"},
			{"id":"p1","name":"Mix · Chill","owner":"richard"}]}}}`, nil)
	host.SubsonicAPIMock.On("Call", mock.MatchedBy(onEndpoint("createPlaylist"))).Return(
		`{"subsonic-response":{"status":"ok","playlist":{"id":"p1"}}}`, nil)
	host.SubsonicAPIMock.On("Call", mock.MatchedBy(onEndpoint("updatePlaylist"))).Return(ok, nil)

	require.NoError(t, savePlaylist("richard", "Mix · Chill", "c", []string{"t1", "t2"}, false, "Daily Mixes"))

	var create, update url.Values
	for _, c := range host.SubsonicAPIMock.Calls {
		uri := c.Arguments.String(0)
		switch endpoint(uri) {
		case "createPlaylist":
			create = query(uri)
		case "updatePlaylist":
			update = query(uri)
		}
	}
	require.Equal(t, "p1", create.Get("playlistId"))
	require.Empty(t, create.Get("name"))
	require.Equal(t, []string{"t1", "t2"}, create["songId"])
	require.Equal(t, "p1", update.Get("playlistId"))
	require.Equal(t, "false", update.Get("public"))
	// the playlist already exists, so wherever the user filed it must be left alone
	require.False(t, create.Has("group"))
	require.False(t, update.Has("group"))
}

func TestSavePlaylistCreatesNew(t *testing.T) {
	resetMocks()
	host.SubsonicAPIMock.On("Call", mock.MatchedBy(onEndpoint("getPlaylists"))).Return(ok, nil)
	host.SubsonicAPIMock.On("Call", mock.MatchedBy(onEndpoint("createPlaylist"))).Return(
		`{"subsonic-response":{"status":"ok","playlist":{"id":"new"}}}`, nil)
	host.SubsonicAPIMock.On("Call", mock.MatchedBy(onEndpoint("updatePlaylist"))).Return(ok, nil)

	require.NoError(t, savePlaylist("richard", "Mix · On Repeat", "c", []string{"t1"}, true, "Daily Mixes"))
	create := query(host.SubsonicAPIMock.Calls[1].Arguments.String(0))
	require.Equal(t, "Mix · On Repeat", create.Get("name"))
	require.Empty(t, create.Get("playlistId"))
	require.Equal(t, "Daily Mixes", create.Get("group"))
}

func TestSavePlaylistNoneSendsNoGroup(t *testing.T) {
	resetMocks()
	host.SubsonicAPIMock.On("Call", mock.MatchedBy(onEndpoint("getPlaylists"))).Return(ok, nil)
	host.SubsonicAPIMock.On("Call", mock.MatchedBy(onEndpoint("createPlaylist"))).Return(
		`{"subsonic-response":{"status":"ok","playlist":{"id":"new"}}}`, nil)
	host.SubsonicAPIMock.On("Call", mock.MatchedBy(onEndpoint("updatePlaylist"))).Return(ok, nil)

	require.NoError(t, savePlaylist("richard", "Mix · On Repeat", "c", []string{"t1"}, true, "None"))
	require.False(t, query(host.SubsonicAPIMock.Calls[1].Arguments.String(0)).Has("group"))
}

func TestSavePlaylistWithoutGroupSendsNone(t *testing.T) {
	resetMocks()
	host.SubsonicAPIMock.On("Call", mock.MatchedBy(onEndpoint("getPlaylists"))).Return(ok, nil)
	host.SubsonicAPIMock.On("Call", mock.MatchedBy(onEndpoint("createPlaylist"))).Return(
		`{"subsonic-response":{"status":"ok","playlist":{"id":"new"}}}`, nil)
	host.SubsonicAPIMock.On("Call", mock.MatchedBy(onEndpoint("updatePlaylist"))).Return(ok, nil)

	require.NoError(t, savePlaylist("richard", "Mix · On Repeat", "c", []string{"t1"}, true, "  "))
	require.False(t, query(host.SubsonicAPIMock.Calls[1].Arguments.String(0)).Has("group"))
}

func TestOnRepeatFromScrobbles(t *testing.T) {
	resetMocks()
	var refs []host.ScrobbleRef
	// t0 played 5 times, t1 4 times, ... t9 played once (left out: min 2 plays).
	for i := 0; i < 10; i++ {
		for n := 0; n < max(5-i/2, 1); n++ {
			refs = append(refs, host.ScrobbleRef{MediaFileID: fmt.Sprintf("t%d", i)})
		}
	}
	host.ScrobbleRetrieverMock.On("GetScrobbles", "richard", mock.Anything).Return(refs, (*host.ScrobbleOptions)(nil), nil)
	var plays []string
	for _, r := range refs {
		plays = append(plays, r.MediaFileID)
	}
	var tracks []*types.Track
	for _, id := range topByCount(countPlays(plays), 2, 20) {
		tracks = append(tracks, &types.Track{ID: id, Artist: "Artist " + id})
	}
	host.MatcherMock.On("MatchSongs", mock.Anything, mock.Anything).Return(tracks, nil)

	songs, err := buildMix(mixJob{Kind: kindOnRepeat}, testCfg(), testNow)
	require.NoError(t, err)
	require.Equal(t, "t0", songs[0].ID)
	for _, s := range songs {
		require.NotEqual(t, "t9", s.ID)
	}
}

func TestRunJobSkipsTinyMix(t *testing.T) {
	resetMocks()
	host.SubsonicAPIMock.On("Call", mock.MatchedBy(onEndpoint("getSongsByUserTag"))).Return(
		`{"subsonic-response":{"status":"ok","songsByUserTag":{"song":[{"id":"a","artist":"A"}]}}}`, nil)
	msg, err := runJob(mixJob{Kind: kindMood, Mood: "chill"}, testCfg(), testNow)
	require.NoError(t, err)
	require.Contains(t, msg, "skipped")
	for _, c := range host.SubsonicAPIMock.Calls {
		require.NotEqual(t, "createPlaylist", endpoint(c.Arguments.String(0)))
	}
}

func TestRunJobMoodMixSaves(t *testing.T) {
	resetMocks()
	var songs []string
	for i := 0; i < 30; i++ {
		songs = append(songs, fmt.Sprintf(`{"id":"s%d","artist":"A%d","playCount":%d}`, i, i%8, i%3))
	}
	host.SubsonicAPIMock.On("Call", mock.MatchedBy(func(uri string) bool {
		return endpoint(uri) == "getSongsByUserTag" && query(uri).Get("tag") == "mood:chill"
	})).Return(`{"subsonic-response":{"status":"ok","songsByUserTag":{"song":[`+strings.Join(songs, ",")+`]}}}`, nil)
	host.SubsonicAPIMock.On("Call", mock.MatchedBy(onEndpoint("getPlaylists"))).Return(ok, nil)
	host.SubsonicAPIMock.On("Call", mock.MatchedBy(onEndpoint("createPlaylist"))).Return(
		`{"subsonic-response":{"status":"ok","playlist":{"id":"p"}}}`, nil)
	host.SubsonicAPIMock.On("Call", mock.MatchedBy(onEndpoint("updatePlaylist"))).Return(ok, nil)

	msg, err := runJob(mixJob{Kind: kindMood, Mood: "chill"}, testCfg(), testNow)
	require.NoError(t, err)
	require.Contains(t, msg, `"Mix · Chill" with 10 tracks`)
}

func TestJobsFromSettings(t *testing.T) {
	resetMocks()
	host.ConfigMock.ExpectedCalls = nil
	host.ConfigMock.On("Get", "enabledMixes").Return(`["onRepeat","mood"]`, true)
	host.ConfigMock.On("Get", "moods").Return("chill, party", true)
	js := jobs()
	b, _ := json.Marshal(js)
	require.JSONEq(t, `[{"kind":"onRepeat"},{"kind":"mood","mood":"chill"},{"kind":"mood","mood":"party"}]`, string(b))
}

func TestSubsonicErrorIsReported(t *testing.T) {
	resetMocks()
	host.SubsonicAPIMock.On("Call", mock.Anything).Return(
		`{"subsonic-response":{"status":"failed","error":{"code":70,"message":"not found"}}}`, nil)
	_, err := songsWithTag("richard", "mood:x")
	require.ErrorContains(t, err, "not found")
}
