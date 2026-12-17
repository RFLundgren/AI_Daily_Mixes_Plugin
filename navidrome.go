package main

// Everything that talks to Navidrome: Subsonic API calls, scrobble history
// and playlist writes.

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/navidrome/navidrome/plugins/pdk/go/host"
	"github.com/navidrome/navidrome/plugins/pdk/go/types"
)

type child struct {
	ID         string     `json:"id"`
	Title      string     `json:"title"`
	Artist     string     `json:"artist"`
	AlbumID    string     `json:"albumId"`
	PlayCount  int64      `json:"playCount"`
	Played     *time.Time `json:"played"`
	Starred    *time.Time `json:"starred"`
	UserRating int32      `json:"userRating"`
}

func (c child) toSong() song {
	s := song{ID: c.ID, Title: c.Title, Artist: c.Artist, AlbumID: c.AlbumID,
		PlayCount: c.PlayCount, Starred: c.Starred != nil, Rating: c.UserRating}
	if c.Played != nil {
		s.Played = c.Played.Unix()
	}
	return s
}

type playlistInfo struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Owner string `json:"owner"`
}

type subsonicEnvelope struct {
	SubsonicResponse struct {
		Status string `json:"status"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
		SearchResult3 struct {
			Song []child `json:"song"`
		} `json:"searchResult3"`
		SongsByUserTag struct {
			Song []child `json:"song"`
		} `json:"songsByUserTag"`
		Playlists struct {
			Playlist []playlistInfo `json:"playlist"`
		} `json:"playlists"`
		Playlist   playlistInfo `json:"playlist"`
		AlbumList2 struct {
			Album []struct {
				Artist    string `json:"artist"`
				PlayCount int64  `json:"playCount"`
			} `json:"album"`
		} `json:"albumList2"`
	} `json:"subsonic-response"`
}

func subsonic(endpoint string, params url.Values) (*subsonicEnvelope, error) {
	respJSON, err := host.SubsonicAPICall(endpoint + "?" + params.Encode())
	if err != nil {
		return nil, err
	}
	var env subsonicEnvelope
	if err := json.Unmarshal([]byte(respJSON), &env); err != nil {
		return nil, fmt.Errorf("parsing %s response: %w", endpoint, err)
	}
	if e := env.SubsonicResponse.Error; e != nil {
		return nil, fmt.Errorf("%s failed: %s (code %d)", endpoint, e.Message, e.Code)
	}
	return &env, nil
}

// allSongs pages through the whole library with search3 (empty query), as
// the library user, so play counts, stars and ratings are that user's.
func allSongs(user string) ([]song, error) {
	const page = 500
	var out []song
	for offset := 0; ; offset += page {
		env, err := subsonic("search3", url.Values{
			"u": {user}, "query": {""}, "songCount": {fmt.Sprint(page)},
			"songOffset": {fmt.Sprint(offset)}, "artistCount": {"0"}, "albumCount": {"0"},
		})
		if err != nil {
			return nil, err
		}
		got := env.SubsonicResponse.SearchResult3.Song
		for _, c := range got {
			out = append(out, c.toSong())
		}
		if len(got) < page {
			return out, nil
		}
	}
}

// songsWithTag returns every track the AI tagger gave this tag (e.g. "mood:chill").
func songsWithTag(user, tag string) ([]song, error) {
	env, err := subsonic("getSongsByUserTag", url.Values{"u": {user}, "tag": {tag}})
	if err != nil {
		return nil, err
	}
	got := env.SubsonicResponse.SongsByUserTag.Song
	out := make([]song, len(got))
	for i, c := range got {
		out[i] = c.toSong()
	}
	return out, nil
}

// scrobbleTrackIDs returns the track ID of every play between from and to
// (unix seconds, inclusive), one entry per play.
func scrobbleTrackIDs(user string, from, to int64) ([]string, error) {
	opts := &host.ScrobbleOptions{FromTimestamp: &from, ToTimestamp: &to, MaxItems: 5000}
	var out []string
	for opts != nil {
		refs, next, err := host.ScrobbleRetrieverGetScrobbles(user, *opts)
		if err != nil {
			return nil, err
		}
		for _, r := range refs {
			out = append(out, r.MediaFileID)
		}
		opts = next
	}
	return out, nil
}

// songsByID fetches metadata for track IDs through the matcher (which
// matches on ID first), keeping the input order and dropping IDs that no
// longer exist.
func songsByID(user string, trackIDs []string) ([]song, error) {
	const batch = 200
	var out []song
	for start := 0; start < len(trackIDs); start += batch {
		end := min(start+batch, len(trackIDs))
		refs := make([]types.SongRef, 0, end-start)
		for _, id := range trackIDs[start:end] {
			refs = append(refs, types.SongRef{ID: id})
		}
		tracks, err := host.MatcherMatchSongs(refs, host.MatchOptions{Username: user})
		if err != nil {
			return nil, err
		}
		for i, t := range tracks {
			if t == nil || t.ID == "" || t.Missing || t.ID != trackIDs[start+i] {
				continue
			}
			s := song{ID: t.ID, Title: t.Title, Artist: t.Artist, AlbumID: t.AlbumID,
				PlayCount: t.PlayCount, Starred: t.Starred, Rating: t.Rating}
			if t.PlayDate != nil {
				s.Played = *t.PlayDate
			}
			out = append(out, s)
		}
	}
	return out, nil
}

// savePlaylist creates the named playlist for the user, or replaces the
// songs of the one that already exists, so its ID (and any pin or download
// in a client like Cirque) stays the same between refreshes.
//
// group is the playlist group a NEW playlist is filed in (a Navidrome
// experimental feature; other servers ignore the parameter). An existing
// playlist is found by name wherever the user has moved it, and is never sent
// a group, so a move the user made is not undone on the next refresh.
// An empty group or "none" files the new playlist in no group.
func savePlaylist(user, name, comment string, trackIDs []string, public bool, group string) error {
	env, err := subsonic("getPlaylists", url.Values{"u": {user}})
	if err != nil {
		return err
	}
	existing := ""
	for _, p := range env.SubsonicResponse.Playlists.Playlist {
		if p.Name == name && (p.Owner == "" || strings.EqualFold(p.Owner, user)) {
			existing = p.ID
			break
		}
	}

	params := url.Values{"u": {user}, "songId": trackIDs}
	if existing != "" {
		params.Set("playlistId", existing)
	} else {
		params.Set("name", name)
		if group = strings.TrimSpace(group); group != "" && !strings.EqualFold(group, "none") {
			params.Set("group", group)
		}
	}
	env, err = subsonic("createPlaylist", params)
	if err != nil {
		return err
	}
	id := env.SubsonicResponse.Playlist.ID
	if id == "" {
		id = existing
	}
	if id == "" {
		return nil
	}
	_, err = subsonic("updatePlaylist", url.Values{
		"u": {user}, "playlistId": {id}, "comment": {comment},
		"public": {fmt.Sprint(public)},
	})
	return err
}

// matchExternal resolves Last.fm tracks to songs you own, using Navidrome's
// matcher (MBID, then ISRC, then fuzzy title + artist).
func matchExternal(user string) matchFunc {
	return func(refs []extTrack) ([]*song, error) {
		const batch = 200
		out := make([]*song, len(refs))
		for start := 0; start < len(refs); start += batch {
			end := min(start+batch, len(refs))
			in := make([]types.SongRef, 0, end-start)
			for _, t := range refs[start:end] {
				in = append(in, types.SongRef{Name: t.Name, MBID: t.MBID, ISRC: t.ISRC, Artist: t.Artist,
					Artists: []types.ArtistRef{{Name: t.Artist}}})
			}
			tracks, err := host.MatcherMatchSongs(in, host.MatchOptions{Username: user})
			if err != nil {
				return nil, err
			}
			for i, t := range tracks {
				if t == nil || t.ID == "" || t.Missing || !sameArtist(refs[start+i].Artist, t.Artist) {
					continue
				}
				s := song{ID: t.ID, Title: t.Title, Artist: t.Artist, AlbumID: t.AlbumID,
					PlayCount: t.PlayCount, Starred: t.Starred, Rating: t.Rating}
				if t.PlayDate != nil {
					s.Played = *t.PlayDate
				}
				out[start+i] = &s
			}
		}
		return out, nil
	}
}

// localTopArtists returns the artists you played most in Navidrome over the
// last `days` days, best first.
func localTopArtists(user string, days int, now int64) ([]string, error) {
	plays, err := scrobbleTrackIDs(user, now-int64(days)*day, now)
	if err != nil {
		return nil, err
	}
	counts := countPlays(plays)
	top := topByCount(counts, 1, 300)
	songs, err := songsByID(user, top)
	if err != nil {
		return nil, err
	}
	byArtist := map[string]float64{}
	names := map[string]string{}
	for _, s := range songs {
		k := artistKey(s.Artist)
		if k == "" {
			continue
		}
		byArtist[k] += float64(counts[s.ID])
		names[k] = s.Artist
	}
	var out []string
	for _, k := range sortedByScore(byArtist) {
		out = append(out, names[k])
	}
	return out, nil
}

// frequentAlbumArtists returns the artists of your most played albums of all
// time (Navidrome's play counts, which go back further than its scrobble
// history), best first.
func frequentAlbumArtists(user string) ([]string, error) {
	env, err := subsonic("getAlbumList2", url.Values{"u": {user}, "type": {"frequent"}, "size": {"200"}})
	if err != nil {
		return nil, err
	}
	score := map[string]float64{}
	names := map[string]string{}
	for _, a := range env.SubsonicResponse.AlbumList2.Album {
		k := artistKey(a.Artist)
		if k == "" || strings.EqualFold(a.Artist, "Various Artists") {
			continue
		}
		score[k] += float64(a.PlayCount)
		names[k] = a.Artist
	}
	var out []string
	for _, k := range sortedByScore(score) {
		out = append(out, names[k])
	}
	return out, nil
}
