package main

// Last.fm client: your top artists (which include plays from Tidal or any
// other app that scrobbles to Last.fm), similar artists and artists' top
// tracks. Responses are cached in the plugin's key-value store so a daily
// rebuild makes only a handful of fresh calls.

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

const (
	lastfmAPI         = "https://ws.audioscrobbler.com/2.0/"
	lastfmCacheTTL    = 7 * 24 * 60 * 60 // similar artists and top tracks barely change
	lastfmUserTTL     = 12 * 60 * 60     // your own top artists: refresh twice a day
	lastfmCachePrefix = "lfm:"
)

type extArtist struct {
	Name  string
	MBID  string
	Match float64 // similarity 0..1 for similar artists, else 0
}

type extTrack struct {
	Name   string
	MBID   string
	ISRC   string
	Artist string
}

// musicSource is what the Daily Mix builder needs from a similarity service
// (Deezer or Last.fm), as an interface so tests can supply canned data.
type musicSource interface {
	SimilarArtists(artist string, limit int) ([]extArtist, error)
	TopTracks(artist string, limit int) ([]extTrack, error)
}

// seedSource lists a user's most played artists over a period ("1month"
// or "3month"), from an outside scrobbling service.
type seedSource interface {
	TopArtists(period string, limit int) ([]extArtist, error)
}

type lastfm struct {
	apiKey string
	user   string
}

func (l lastfm) call(method string, params url.Values, ttl int64, out any) error {
	params.Set("method", method)
	params.Set("api_key", l.apiKey)
	params.Set("format", "json")
	cacheKey := lastfmCachePrefix + method + ":" + strings.ToLower(params.Get("artist")+"|"+params.Get("user")+"|"+params.Get("period")+"|"+params.Get("limit"))

	return cachedGetJSON("last.fm "+method, cacheKey, lastfmAPI+"?"+params.Encode(), ttl, out, func(body []byte) error {
		var apiErr struct {
			Error   int    `json:"error"`
			Message string `json:"message"`
		}
		if json.Unmarshal(body, &apiErr) == nil && apiErr.Error != 0 {
			if apiErr.Error == 29 { // rate limit
				return errRetry{fmt.Errorf("%s (error %d)", apiErr.Message, apiErr.Error)}
			}
			return fmt.Errorf("%s (error %d)", apiErr.Message, apiErr.Error)
		}
		return nil
	})
}

type lfmArtist struct {
	Name  string `json:"name"`
	MBID  string `json:"mbid"`
	Match string `json:"match"`
}

func (a lfmArtist) toExt() extArtist {
	m, _ := strconv.ParseFloat(a.Match, 64)
	return extArtist{Name: a.Name, MBID: a.MBID, Match: m}
}

func (l lastfm) TopArtists(period string, limit int) ([]extArtist, error) {
	var r struct {
		TopArtists struct {
			Artist []lfmArtist `json:"artist"`
		} `json:"topartists"`
	}
	err := l.call("user.gettopartists", url.Values{"user": {l.user}, "period": {period}, "limit": {fmt.Sprint(limit)}}, lastfmUserTTL, &r)
	out := make([]extArtist, 0, len(r.TopArtists.Artist))
	for _, a := range r.TopArtists.Artist {
		out = append(out, a.toExt())
	}
	return out, err
}

func (l lastfm) SimilarArtists(artist string, limit int) ([]extArtist, error) {
	var r struct {
		Similar struct {
			Artist []lfmArtist `json:"artist"`
		} `json:"similarartists"`
	}
	err := l.call("artist.getsimilar", url.Values{"artist": {artist}, "autocorrect": {"1"}, "limit": {fmt.Sprint(limit)}}, lastfmCacheTTL, &r)
	out := make([]extArtist, 0, len(r.Similar.Artist))
	for _, a := range r.Similar.Artist {
		out = append(out, a.toExt())
	}
	return out, err
}

func (l lastfm) TopTracks(artist string, limit int) ([]extTrack, error) {
	var r struct {
		TopTracks struct {
			Track []struct {
				Name   string `json:"name"`
				MBID   string `json:"mbid"`
				Artist struct {
					Name string `json:"name"`
				} `json:"artist"`
			} `json:"track"`
		} `json:"toptracks"`
	}
	err := l.call("artist.gettoptracks", url.Values{"artist": {artist}, "autocorrect": {"1"}, "limit": {fmt.Sprint(limit)}}, lastfmCacheTTL, &r)
	out := make([]extTrack, 0, len(r.TopTracks.Track))
	for _, t := range r.TopTracks.Track {
		a := t.Artist.Name
		if a == "" {
			a = artist
		}
		out = append(out, extTrack{Name: t.Name, MBID: t.MBID, Artist: a})
	}
	return out, err
}
