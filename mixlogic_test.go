package main

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

var testNow = time.Date(2026, 12, 13, 5, 0, 0, 0, time.UTC)

func mk(id, artist, album string, plays int64) song {
	return song{ID: id, Artist: artist, AlbumID: album, PlayCount: plays}
}

func TestTopByCount(t *testing.T) {
	counts := countPlays([]string{"a", "b", "a", "c", "a", "b", "d"})
	require.Equal(t, []string{"a", "b"}, topByCount(counts, 2, 10))
	require.Equal(t, []string{"a", "b", "c"}, topByCount(counts, 1, 3))
}

func TestSpaceArtistsKeepsArtistsApart(t *testing.T) {
	var in []song
	for i := 0; i < 4; i++ {
		in = append(in, mk(fmt.Sprintf("x%d", i), "X", "", 0))
	}
	for _, a := range []string{"A", "B", "C", "D", "E", "F", "G", "H", "I", "J", "K", "L"} {
		in = append(in, mk("id-"+a, a, "", 0))
	}
	out := spaceArtists(in, 3)
	require.Len(t, out, len(in))
	last := -10
	for i, s := range out {
		if s.Artist == "X" {
			require.Greater(t, i-last, 3, "X repeated too soon at %d", i)
			last = i
		}
	}
	require.Equal(t, "X", out[0].Artist, "the top-ranked song still leads")
}

func TestSpaceArtistsFallsBackWhenNothingFits(t *testing.T) {
	in := []song{mk("1", "X", "", 0), mk("2", "X", "", 0), mk("3", "X", "", 0)}
	require.Equal(t, []string{"1", "2", "3"}, ids(spaceArtists(in, 5)))
}

func TestSpaceArtistsAvoidsSameAlbumBackToBack(t *testing.T) {
	in := []song{mk("1", "", "al", 0), mk("2", "", "al", 0), mk("3", "", "other", 0)}
	require.Equal(t, []string{"1", "3", "2"}, ids(spaceArtists(in, 0)))
}

func TestBlendShares(t *testing.T) {
	var a, b []song
	for i := 0; i < 50; i++ {
		a = append(a, mk(fmt.Sprintf("a%d", i), "", "", 1))
		b = append(b, mk(fmt.Sprintf("b%d", i), "", "", 0))
	}
	out := blend(a, b, 0.6, 20)
	require.Len(t, out, 20)
	nA := 0
	for _, s := range out {
		if s.ID[0] == 'a' {
			nA++
		}
	}
	require.InDelta(t, 12, nA, 1)
	// Spread out: never more than 3 of one kind in a row at 60/40.
	run, prev := 0, byte(0)
	for _, s := range out {
		if s.ID[0] == prev {
			run++
		} else {
			run, prev = 1, s.ID[0]
		}
		require.LessOrEqual(t, run, 3)
	}
	// When one side runs out the other fills.
	require.Len(t, blend(a[:2], b, 0.9, 10), 10)
}

func TestForgottenFavourite(t *testing.T) {
	now := testNow.Unix()
	old := now - 200*day
	recent := now - 10*day
	require.True(t, isForgottenFavourite(song{Starred: true, Played: old}, now, 5, 180))
	require.True(t, isForgottenFavourite(song{PlayCount: 9, Played: old}, now, 5, 180))
	require.False(t, isForgottenFavourite(song{PlayCount: 9, Played: recent}, now, 5, 180))
	require.False(t, isForgottenFavourite(song{PlayCount: 1, Played: old}, now, 5, 180))
	require.False(t, isForgottenFavourite(song{Starred: true}, now, 5, 180), "never played")
}

func TestMoodMixSkipsRecentAndBlends(t *testing.T) {
	now := testNow.Unix()
	var pool []song
	for i := 0; i < 40; i++ {
		s := mk(fmt.Sprintf("p%d", i), fmt.Sprintf("Artist%d", i%10), "", int64(i%4))
		if i == 1 {
			s.Played = now - day // played yesterday: must be skipped
		}
		pool = append(pool, s)
	}
	out := buildMoodMix(pool, 20, 0.5, 2, now, dailyRand(testNow, "chill"))
	require.Len(t, out, 20)
	for _, s := range out {
		require.NotEqual(t, "p1", s.ID)
	}
	again := buildMoodMix(pool, 20, 0.5, 2, now, dailyRand(testNow, "chill"))
	require.Equal(t, ids(out), ids(again), "same day, same mix")
	tomorrow := buildMoodMix(pool, 20, 0.5, 2, now, dailyRand(testNow.Add(24*time.Hour), "chill"))
	require.NotEqual(t, ids(out), ids(tomorrow), "different day, different mix")
}

func TestCapPerArtistAndDedupe(t *testing.T) {
	in := []song{mk("1", "A", "", 0), mk("2", "a ", "", 0), mk("3", "A", "", 0), mk("1", "B", "", 0), mk("4", "B", "", 0)}
	require.Equal(t, []string{"1", "2", "4"}, ids(capPerArtist(dedupe(in), 2)))
}

func TestTimeCapsuleWindows(t *testing.T) {
	ws := timeCapsuleWindows(testNow, 2, 7)
	require.Len(t, ws, 2)
	lastYear := time.Date(2025, 12, 13, 5, 0, 0, 0, time.UTC).Unix()
	require.Equal(t, lastYear-7*day, ws[0][0])
	require.Equal(t, lastYear+7*day, ws[0][1])
}

func TestJobNames(t *testing.T) {
	require.Equal(t, "Mix · On Repeat", mixJob{Kind: kindOnRepeat}.name("Mix · "))
	require.Equal(t, "Mix · Chill", mixJob{Kind: kindMood, Mood: "chill"}.name("Mix · "))
	require.Equal(t, []string{"chill", "deep focus"}, parseList(" chill, ,deep focus "))
	require.Equal(t, "Deep Focus", titleCase("deep focus"))
}
