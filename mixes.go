package main

import (
	"fmt"
	"sort"
	"time"
)

// mixJob is one playlist to (re)build. It is the task-queue payload, so each
// mix runs as its own task with its own time limit and retries.
type mixJob struct {
	Kind string `json:"kind"`
	Mood string `json:"mood,omitempty"`
}

const (
	kindOnRepeat    = "onRepeat"
	kindForgotten   = "forgottenFavourites"
	kindTimeCapsule = "timeCapsule"
	kindMood        = "mood"
)

// settings are read once per job from the plugin config.
type settings struct {
	User           string
	Prefix         string
	Size           int
	Spacing        int
	SkipRecentDays int
	FamiliarShare  float64
	Public         bool
}

func (j mixJob) name(prefix string) string {
	switch j.Kind {
	case kindOnRepeat:
		return prefix + "On Repeat"
	case kindForgotten:
		return prefix + "Forgotten Favourites"
	case kindTimeCapsule:
		return prefix + "Time Capsule"
	case kindMood:
		return prefix + titleCase(j.Mood)
	}
	return prefix + j.Kind
}

func (j mixJob) description() string {
	switch j.Kind {
	case kindOnRepeat:
		return "Your most played tracks of the last 30 days."
	case kindForgotten:
		return "Tracks you loved, starred or played a lot, but haven't played in 6 months or more."
	case kindTimeCapsule:
		return "What you played most around this time of year in earlier years."
	case kindMood:
		return fmt.Sprintf("Tracks tagged mood:%s, mixing artists you play with ones you rarely hear.", j.Mood)
	}
	return ""
}

// buildMix computes a mix's tracks. It never writes anything.
func buildMix(j mixJob, cfg settings, now time.Time) ([]song, error) {
	nowUnix := now.Unix()
	r := dailyRand(now, j.name(""))
	switch j.Kind {
	case kindOnRepeat:
		plays, err := scrobbleTrackIDs(cfg.User, nowUnix-30*day, nowUnix)
		if err != nil {
			return nil, err
		}
		top := topByCount(countPlays(plays), 2, cfg.Size*2)
		songs, err := songsByID(cfg.User, top)
		if err != nil {
			return nil, err
		}
		return firstN(spaceArtists(capPerArtist(songs, 5), 3), cfg.Size), nil

	case kindForgotten:
		all, err := allSongs(cfg.User)
		if err != nil {
			return nil, err
		}
		var cands []song
		for _, s := range all {
			if isForgottenFavourite(s, nowUnix, 5, 180) {
				cands = append(cands, s)
			}
		}
		scores := make(map[string]float64, len(cands))
		for _, s := range cands {
			scores[s.ID] = favouriteScore(s, r)
		}
		sort.SliceStable(cands, func(a, b int) bool { return scores[cands[a].ID] > scores[cands[b].ID] })
		return firstN(spaceArtists(firstN(capPerArtist(cands, 3), cfg.Size), cfg.Spacing), cfg.Size), nil

	case kindTimeCapsule:
		var plays []string
		for _, w := range timeCapsuleWindows(now, 5, 21) {
			p, err := scrobbleTrackIDs(cfg.User, w[0], w[1])
			if err != nil {
				return nil, err
			}
			plays = append(plays, p...)
		}
		top := topByCount(countPlays(plays), 1, cfg.Size*3)
		songs, err := songsByID(cfg.User, top)
		if err != nil {
			return nil, err
		}
		return firstN(spaceArtists(firstN(capPerArtist(songs, 3), cfg.Size), cfg.Spacing), cfg.Size), nil

	case kindMood:
		pool, err := songsWithTag(cfg.User, "mood:"+j.Mood)
		if err != nil {
			return nil, err
		}
		mix := buildMoodMix(dedupe(pool), cfg.Size*3, cfg.FamiliarShare, cfg.SkipRecentDays, nowUnix, r)
		return firstN(spaceArtists(firstN(capPerArtist(mix, 4), cfg.Size), cfg.Spacing), cfg.Size), nil
	}
	return nil, fmt.Errorf("unknown mix kind %q", j.Kind)
}

func firstN(s []song, n int) []song {
	if n >= 0 && len(s) > n {
		return s[:n]
	}
	return s
}
