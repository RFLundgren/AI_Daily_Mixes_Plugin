package main

// Deezer client for similar artists ("related") and artists' top tracks.
// Deezer's public API is free and needs no key or account.

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

const (
	deezerAPI      = "https://api.deezer.com"
	deezerCacheTTL = 7 * 24 * 60 * 60
)

type deezer struct{}

type deezerErr struct {
	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
		Code    int    `json:"code"`
	} `json:"error"`
}

func deezerAPIErr(body []byte) error {
	var e deezerErr
	if json.Unmarshal(body, &e) == nil && e.Error != nil {
		err := fmt.Errorf("%s (code %d)", e.Error.Message, e.Error.Code)
		if e.Error.Code == 4 { // quota: 50 requests per 5 seconds
			return errRetry{err}
		}
		return err
	}
	return nil
}

func (deezer) get(path string, out any) error {
	return cachedGetJSON("deezer", "dz:"+strings.ToLower(path), deezerAPI+path, deezerCacheTTL, out, deezerAPIErr)
}

// artistID finds Deezer's ID for an artist name, preferring an exact
// (case-insensitive) name match over Deezer's first search result.
func (d deezer) artistID(name string) (int64, string, error) {
	var r struct {
		Data []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"data"`
	}
	if err := d.get("/search/artist?limit=5&q="+url.QueryEscape(name), &r); err != nil {
		return 0, "", err
	}
	if len(r.Data) == 0 {
		return 0, "", fmt.Errorf("artist %q not found on Deezer", name)
	}
	for _, a := range r.Data {
		if artistKey(a.Name) == artistKey(name) {
			return a.ID, a.Name, nil
		}
	}
	return r.Data[0].ID, r.Data[0].Name, nil
}

func (d deezer) SimilarArtists(artist string, limit int) ([]extArtist, error) {
	id, _, err := d.artistID(artist)
	if err != nil {
		return nil, err
	}
	var r struct {
		Data []struct {
			Name string `json:"name"`
		} `json:"data"`
	}
	if err := d.get(fmt.Sprintf("/artist/%d/related?limit=%d", id, limit), &r); err != nil {
		return nil, err
	}
	// Deezer gives no similarity score, only an order: turn rank into one.
	out := make([]extArtist, 0, len(r.Data))
	for i, a := range r.Data {
		out = append(out, extArtist{Name: a.Name, Match: 1 - float64(i)/float64(len(r.Data)+1)})
	}
	return out, nil
}

func (d deezer) TopTracks(artist string, limit int) ([]extTrack, error) {
	id, _, err := d.artistID(artist)
	if err != nil {
		return nil, err
	}
	var r struct {
		Data []struct {
			Title  string `json:"title"`
			ISRC   string `json:"isrc"`
			Artist struct {
				Name string `json:"name"`
			} `json:"artist"`
		} `json:"data"`
	}
	if err := d.get(fmt.Sprintf("/artist/%d/top?limit=%d", id, limit), &r); err != nil {
		return nil, err
	}
	out := make([]extTrack, 0, len(r.Data))
	for _, t := range r.Data {
		a := t.Artist.Name
		if a == "" {
			a = artist
		}
		out = append(out, extTrack{Name: t.Title, ISRC: t.ISRC, Artist: a})
	}
	return out, nil
}
