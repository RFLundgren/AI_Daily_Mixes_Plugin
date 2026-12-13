package main

// Pure mix-building logic: no host calls here, so all of it is unit-testable
// with plain Go tests.

import (
	"hash/fnv"
	"math"
	"math/rand"
	"sort"
	"strings"
	"time"
)

// song is the compact view of a track that every mix works from.
type song struct {
	ID        string
	Title     string
	Artist    string
	AlbumID   string
	PlayCount int64
	Played    int64 // unix seconds of the last play, 0 = never
	Starred   bool
	Rating    int32
}

const day = int64(24 * 60 * 60)

// dailyRand returns a random source seeded by the date and the mix name, so
// a mix is stable for a whole day (rebuilding it twice gives the same list)
// but different tomorrow, and two mixes built on the same day differ.
func dailyRand(now time.Time, mixName string) *rand.Rand {
	h := fnv.New64a()
	h.Write([]byte(now.UTC().Format("2006-01-02")))
	h.Write([]byte{0})
	h.Write([]byte(mixName))
	return rand.New(rand.NewSource(int64(h.Sum64())))
}

// countPlays turns scrobbles into a per-track play count.
func countPlays(trackIDs []string) map[string]int {
	counts := make(map[string]int, len(trackIDs))
	for _, id := range trackIDs {
		counts[id]++
	}
	return counts
}

// topByCount returns track IDs ordered by play count (highest first), ties
// broken by ID so the order is deterministic. Tracks below minPlays are left
// out.
func topByCount(counts map[string]int, minPlays, limit int) []string {
	ids := make([]string, 0, len(counts))
	for id, c := range counts {
		if c >= minPlays {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool {
		ci, cj := counts[ids[i]], counts[ids[j]]
		if ci != cj {
			return ci > cj
		}
		return ids[i] < ids[j]
	})
	if limit > 0 && len(ids) > limit {
		ids = ids[:limit]
	}
	return ids
}

// isForgottenFavourite: a track you clearly liked (starred, rated 4+, or
// played at least minPlays times) but haven't played in staleDays.
func isForgottenFavourite(s song, now int64, minPlays int64, staleDays int) bool {
	liked := s.Starred || s.Rating >= 4 || s.PlayCount >= minPlays
	if !liked || s.Played == 0 {
		return false
	}
	return now-s.Played >= int64(staleDays)*day
}

// favouriteScore ranks forgotten favourites: stars and ratings count most,
// then how often it was played, plus a little randomness so the mix rotates.
func favouriteScore(s song, r *rand.Rand) float64 {
	score := math.Log1p(float64(s.PlayCount))
	if s.Starred {
		score += 2
	}
	if s.Rating > 0 {
		score += float64(s.Rating) / 2
	}
	return score + r.Float64()*1.5
}

// playedRecently reports whether a track was played within the last n days.
func playedRecently(s song, now int64, days int) bool {
	return days > 0 && s.Played > 0 && now-s.Played < int64(days)*day
}

// artistAffinity sums play counts per artist across a pool, as a cheap
// measure of how much you like each artist.
func artistAffinity(pool []song) map[string]int64 {
	aff := make(map[string]int64)
	for _, s := range pool {
		aff[artistKey(s.Artist)] += s.PlayCount
	}
	return aff
}

func artistKey(a string) string { return strings.ToLower(strings.TrimSpace(a)) }

// weightedPick orders songs by a weighted random draw: each song's chance of
// coming early is proportional to its weight (Efraimidis-Spirakis keys).
func weightedPick(songs []song, weight func(song) float64, r *rand.Rand) []song {
	type keyed struct {
		s   song
		key float64
	}
	ks := make([]keyed, 0, len(songs))
	for _, s := range songs {
		w := weight(s)
		if w <= 0 {
			w = 1e-6
		}
		u := r.Float64()
		if u == 0 {
			u = 1e-12
		}
		ks = append(ks, keyed{s, math.Pow(u, 1/w)})
	}
	sort.SliceStable(ks, func(i, j int) bool { return ks[i].key > ks[j].key })
	out := make([]song, len(ks))
	for i, k := range ks {
		out[i] = k.s
	}
	return out
}

// buildMoodMix builds a mix from a mood tag's pool. It blends songs you play
// (weighted towards artists you play a lot) with songs you rarely or never
// play, in roughly familiarShare : (1-familiarShare), skipping anything played
// in the last skipRecentDays.
func buildMoodMix(pool []song, size int, familiarShare float64, skipRecentDays int, now int64, r *rand.Rand) []song {
	aff := artistAffinity(pool)
	var familiar, fresh []song
	for _, s := range pool {
		if playedRecently(s, now, skipRecentDays) {
			continue
		}
		if s.PlayCount > 0 || s.Starred {
			familiar = append(familiar, s)
		} else {
			fresh = append(fresh, s)
		}
	}
	weight := func(s song) float64 {
		w := 1 + math.Log1p(float64(aff[artistKey(s.Artist)]))
		if s.Starred {
			w += 1
		}
		if s.Rating > 0 {
			w += float64(s.Rating) / 3
		}
		return w
	}
	familiar = weightedPick(familiar, weight, r)
	fresh = weightedPick(fresh, weight, r)
	return blend(familiar, fresh, familiarShare, size)
}

// blend interleaves two ranked lists so that about share of the result comes
// from a and the rest from b, spread evenly rather than in blocks. When one
// list runs out the other fills the remaining slots.
func blend(a, b []song, share float64, size int) []song {
	if share < 0 {
		share = 0
	}
	if share > 1 {
		share = 1
	}
	out := make([]song, 0, size)
	ai, bi := 0, 0
	takenA := 0
	for len(out) < size && (ai < len(a) || bi < len(b)) {
		// Take from a when doing so keeps its share at or under target.
		wantA := float64(takenA+1) <= share*float64(len(out)+1)+0.5
		if (wantA && ai < len(a)) || bi >= len(b) {
			out = append(out, a[ai])
			ai++
			takenA++
		} else {
			out = append(out, b[bi])
			bi++
		}
	}
	return out
}

// spaceArtists reorders a ranked list so the same artist doesn't come back
// within `spacing` tracks and the same album never plays twice in a row. It
// keeps the input order as much as it can: at each step it takes the
// highest-ranked song that fits, and only breaks the rule when nothing fits.
func spaceArtists(in []song, spacing int) []song {
	remaining := append([]song(nil), in...)
	out := make([]song, 0, len(in))
	for len(remaining) > 0 {
		pick := -1
		for i, s := range remaining {
			if fitsAfter(out, s, spacing) {
				pick = i
				break
			}
		}
		if pick < 0 {
			pick = 0
		}
		out = append(out, remaining[pick])
		remaining = append(remaining[:pick], remaining[pick+1:]...)
	}
	return out
}

func fitsAfter(out []song, s song, spacing int) bool {
	if n := len(out); n > 0 && s.AlbumID != "" && out[n-1].AlbumID == s.AlbumID {
		return false
	}
	key := artistKey(s.Artist)
	if key == "" {
		return true
	}
	for i := len(out) - 1; i >= 0 && i >= len(out)-spacing; i-- {
		if artistKey(out[i].Artist) == key {
			return false
		}
	}
	return true
}

// dedupe drops repeated track IDs, keeping the first.
func dedupe(in []song) []song {
	seen := make(map[string]bool, len(in))
	out := in[:0:0]
	for _, s := range in {
		if s.ID == "" || seen[s.ID] {
			continue
		}
		seen[s.ID] = true
		out = append(out, s)
	}
	return out
}

// capPerArtist keeps at most max songs by any one artist (0 = no cap).
func capPerArtist(in []song, max int) []song {
	if max <= 0 {
		return in
	}
	counts := map[string]int{}
	out := in[:0:0]
	for _, s := range in {
		k := artistKey(s.Artist)
		if k != "" && counts[k] >= max {
			continue
		}
		counts[k]++
		out = append(out, s)
	}
	return out
}

// timeCapsuleWindows returns, for each of the last `years` years, a window of
// +-halfWidthDays around today's date in that year.
func timeCapsuleWindows(now time.Time, years, halfWidthDays int) [][2]int64 {
	var ws [][2]int64
	for y := 1; y <= years; y++ {
		c := now.AddDate(-y, 0, 0)
		ws = append(ws, [2]int64{
			c.AddDate(0, 0, -halfWidthDays).Unix(),
			c.AddDate(0, 0, halfWidthDays).Unix(),
		})
	}
	return ws
}

func ids(songs []song) []string {
	out := make([]string, len(songs))
	for i, s := range songs {
		out[i] = s.ID
	}
	return out
}

func parseList(raw string) []string {
	var out []string
	for _, p := range strings.Split(raw, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func titleCase(s string) string {
	words := strings.Fields(s)
	for i, w := range words {
		words[i] = strings.ToUpper(w[:1]) + w[1:]
	}
	return strings.Join(words, " ")
}
