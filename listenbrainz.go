package main

// ListenBrainz client for a user's top artists. Public statistics need no
// token. ListenBrainz can import a Last.fm history, so plays from Tidal that
// were scrobbled to Last.fm can reach the mixes this way.

import (
	"fmt"
	"net/url"
	"strings"
)

const (
	listenbrainzAPI = "https://api.listenbrainz.org/1"
	lbCacheTTL      = 12 * 60 * 60
)

type listenbrainz struct{ user string }

func (l listenbrainz) TopArtists(period string, limit int) ([]extArtist, error) {
	rng := map[string]string{"1month": "month", "3month": "quarter", "12month": "year"}[period]
	if rng == "" {
		rng = "month"
	}
	var r struct {
		Payload struct {
			Artists []struct {
				Name string   `json:"artist_name"`
				MBID []string `json:"artist_mbids"`
			} `json:"artists"`
		} `json:"payload"`
	}
	path := fmt.Sprintf("/stats/user/%s/artists?range=%s&count=%d", url.PathEscape(l.user), rng, limit)
	if err := cachedGetJSON("listenbrainz", "lb:"+strings.ToLower(path), listenbrainzAPI+path, lbCacheTTL, &r, nil); err != nil {
		return nil, err
	}
	out := make([]extArtist, 0, len(r.Payload.Artists))
	for _, a := range r.Payload.Artists {
		e := extArtist{Name: a.Name}
		if len(a.MBID) > 0 {
			e.MBID = a.MBID[0]
		}
		out = append(out, e)
	}
	return out, nil
}
