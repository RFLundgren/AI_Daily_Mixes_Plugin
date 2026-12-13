package main

// Daily Mixes and Discover: seeded from your top artists (Last.fm history,
// which includes plays from Tidal or anything else that scrobbles there,
// plus Navidrome's own plays), grouped by Last.fm similarity, and widened
// with similar artists. Only tracks you own end up in a mix.

import (
	"fmt"
	"math"
	"math/rand"
	"sort"
	"strings"
	"time"
)

// matchFunc resolves external tracks to library songs. The result has one
// entry per input, nil where you don't own the track.
type matchFunc func([]extTrack) ([]*song, error)

type builtMix struct {
	Name        string
	Description string
	Songs       []song
}

type dailyMixParams struct {
	Count         int     // how many Daily Mixes
	Size          int     // tracks per mix
	Spacing       int     // artist spacing
	FamiliarShare float64 // share of seed-artist tracks in a Daily Mix
	Prefix        string
	BuildDaily    bool
	BuildDiscover bool
}

const (
	maxSeeds          = 24
	similarPerSeed    = 8
	seedTopTracks     = 30
	similarTopTracks  = 10
	discoverPerArtist = 2
)

// seedArtists merges your Last.fm top artists over 1 and 3 months with the
// artists you play most in Navidrome, best first, without duplicates.
func seedArtists(lists ...[]string) []string {
	seen := map[string]bool{}
	var out []string
	// Round-robin so each source gets its top artists in early.
	for i := 0; ; i++ {
		added := false
		for _, l := range lists {
			if i >= len(l) {
				continue
			}
			added = true
			k := artistKey(l[i])
			if k == "" || seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, l[i])
		}
		if !added || len(out) >= maxSeeds {
			break
		}
	}
	return firstNStr(out, maxSeeds)
}

// clusterSeeds groups seed artists so each Daily Mix has a coherent sound:
// the best unassigned seed starts a group, and later seeds join it when
// Last.fm lists them as similar to a member (in either direction).
func clusterSeeds(seeds []string, similar map[string][]extArtist, count int) [][]string {
	isSimilar := func(a, b string) bool {
		for _, s := range similar[artistKey(a)] {
			if artistKey(s.Name) == artistKey(b) {
				return true
			}
		}
		return false
	}
	assigned := map[string]bool{}
	var clusters [][]string
	for _, s := range seeds {
		if assigned[s] {
			continue
		}
		if len(clusters) >= count {
			break
		}
		group := []string{s}
		assigned[s] = true
		for _, o := range seeds {
			if assigned[o] {
				continue
			}
			for _, m := range group {
				if isSimilar(m, o) || isSimilar(o, m) {
					group = append(group, o)
					assigned[o] = true
					break
				}
			}
		}
		clusters = append(clusters, group)
	}
	return clusters
}

// buildDailyMixes builds Daily Mix 1..N and Discover.
func buildDailyMixes(src musicSource, match matchFunc, localTop []string, p dailyMixParams, now time.Time) ([]builtMix, error) {
	var lists [][]string
	for _, period := range []string{"1month", "3month"} {
		as, err := src.TopArtists(period, maxSeeds)
		if err != nil {
			return nil, err
		}
		lists = append(lists, extNames(as))
	}
	lists = append(lists, localTop)
	seeds := seedArtists(lists...)
	logf("Daily Mixes: Last.fm top artists %d (1 month) and %d (3 months); %d seed artists in total", len(lists[0]), len(lists[1]), len(seeds))
	if len(seeds) == 0 {
		return nil, fmt.Errorf("no listening history found on Last.fm or in Navidrome")
	}

	similar := map[string][]extArtist{}
	for _, s := range seeds {
		sims, err := src.SimilarArtists(s, 30)
		if err != nil {
			// One unknown artist (Last.fm error 6) must not sink every mix.
			logf("Last.fm has no similar artists for %q: %v", s, err)
			continue
		}
		similar[artistKey(s)] = sims
	}
	seedSet := map[string]bool{}
	for _, s := range seeds {
		seedSet[artistKey(s)] = true
	}

	var out []builtMix
	if p.BuildDaily {
		clusters := clusterSeeds(seeds, similar, p.Count)
		for i, group := range clusters {
			mix, err := buildOneDailyMix(src, match, group, similar, seedSet, p, dailyRand(now, fmt.Sprintf("daily%d", i)))
			if err != nil {
				return nil, err
			}
			out = append(out, builtMix{
				Name:        fmt.Sprintf("%sDaily Mix %d", p.Prefix, i+1),
				Description: "Built around " + joinNames(group, 3) + ", plus similar artists from your library.",
				Songs:       mix,
			})
		}
	}
	if p.BuildDiscover {
		// Seeded by week, so Discover changes weekly like its namesake.
		year, week := now.ISOWeek()
		r := dailyRand(time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC), fmt.Sprintf("discover-w%d", week))
		mix, err := buildDiscover(src, match, seeds, similar, seedSet, p, r)
		if err != nil {
			return nil, err
		}
		out = append(out, builtMix{
			Name:        p.Prefix + "Discover",
			Description: "Tracks you own but have never played, by artists similar to the ones you listen to most. Changes weekly.",
			Songs:       mix,
		})
	}
	return out, nil
}

func buildOneDailyMix(src musicSource, match matchFunc, group []string, similar map[string][]extArtist, seedSet map[string]bool, p dailyMixParams, r *rand.Rand) ([]song, error) {
	var famRefs []extTrack
	for _, a := range group {
		ts, err := src.TopTracks(a, seedTopTracks)
		if err != nil {
			logf("Last.fm has no top tracks for %q: %v", a, err)
			continue
		}
		famRefs = append(famRefs, ts...)
	}
	// Similar artists to the group (not themselves seeds), best match first.
	score := map[string]float64{}
	names := map[string]string{}
	for _, a := range group {
		for i, s := range similar[artistKey(a)] {
			if i >= similarPerSeed {
				break
			}
			k := artistKey(s.Name)
			if seedSet[k] {
				continue
			}
			score[k] += s.Match
			names[k] = s.Name
		}
	}
	simArtists := sortedByScore(score)
	var discRefs []extTrack
	for _, k := range firstNStr(simArtists, similarPerSeed*2) {
		ts, err := src.TopTracks(names[k], similarTopTracks)
		if err != nil {
			logf("Last.fm has no top tracks for %q: %v", names[k], err)
			continue
		}
		discRefs = append(discRefs, ts...)
	}

	familiar, err := owned(match, famRefs)
	if err != nil {
		return nil, err
	}
	discovery, err := owned(match, discRefs)
	if err != nil {
		return nil, err
	}
	logf("Daily Mix around %s: %d tracks by these artists and %d by %d similar artists found in your library",
		joinNames(group, 3), len(familiar), len(discovery), len(simArtists))
	familiar = weightedPick(dedupe(familiar), func(s song) float64 { return 1 + math.Log1p(float64(s.PlayCount)) }, r)
	discovery = weightedPick(dedupe(discovery), func(s song) float64 { return 1 + score[artistKey(s.Artist)] }, r)
	mix := blend(capPerArtist(familiar, 6), capPerArtist(discovery, 3), p.FamiliarShare, p.Size*2)
	return firstN(spaceArtists(firstN(capPerArtist(dedupe(mix), 6), p.Size), p.Spacing), p.Size), nil
}

func buildDiscover(src musicSource, match matchFunc, seeds []string, similar map[string][]extArtist, seedSet map[string]bool, p dailyMixParams, r *rand.Rand) ([]song, error) {
	score := map[string]float64{}
	names := map[string]string{}
	for _, s := range seeds {
		for _, a := range similar[artistKey(s)] {
			k := artistKey(a.Name)
			if seedSet[k] {
				continue
			}
			score[k] += a.Match
			names[k] = a.Name
		}
	}
	var refs []extTrack
	for _, k := range firstNStr(sortedByScore(score), 40) {
		ts, err := src.TopTracks(names[k], similarTopTracks)
		if err != nil {
			logf("Last.fm has no top tracks for %q: %v", names[k], err)
			continue
		}
		refs = append(refs, ts...)
	}
	got, err := owned(match, refs)
	if err != nil {
		return nil, err
	}
	var unplayed []song
	for _, s := range dedupe(got) {
		if s.PlayCount == 0 {
			unplayed = append(unplayed, s)
		}
	}
	logf("Discover: %d tracks by similar artists found in your library, %d never played", len(got), len(unplayed))
	unplayed = weightedPick(unplayed, func(s song) float64 { return 1 + score[artistKey(s.Artist)] }, r)
	return firstN(spaceArtists(firstN(capPerArtist(unplayed, discoverPerArtist), p.Size), p.Spacing), p.Size), nil
}

func owned(match matchFunc, refs []extTrack) ([]song, error) {
	if len(refs) == 0 {
		return nil, nil
	}
	got, err := match(refs)
	if err != nil {
		return nil, err
	}
	var out []song
	for _, s := range got {
		if s != nil {
			out = append(out, *s)
		}
	}
	return out, nil
}

// sameArtist guards against the matcher's fuzzy title match picking a
// same-named song by someone else.
func sameArtist(want, got string) bool {
	w, g := artistKey(want), artistKey(got)
	if w == "" || g == "" {
		return true
	}
	return w == g || strings.Contains(g, w) || strings.Contains(w, g)
}

func sortedByScore(score map[string]float64) []string {
	keys := make([]string, 0, len(score))
	for k := range score {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if score[keys[i]] != score[keys[j]] {
			return score[keys[i]] > score[keys[j]]
		}
		return keys[i] < keys[j]
	})
	return keys
}

func extNames(as []extArtist) []string {
	out := make([]string, len(as))
	for i, a := range as {
		out[i] = a.Name
	}
	return out
}

func firstNStr(s []string, n int) []string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func joinNames(names []string, n int) string {
	if len(names) > n {
		names = names[:n]
	}
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}
