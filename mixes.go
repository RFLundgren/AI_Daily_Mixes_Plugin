package main

import (
	"fmt"

	"github.com/navidrome/navidrome/plugins/pdk/go/pdk"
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
	kindLastfm      = "lastfm" // Daily Mixes + Discover, built together

	// Settings values for the two Last.fm mixes; both become one kindLastfm job.
	enableDaily    = "dailyMixes"
	enableDiscover = "discover"
)

// settings are read once per job from the plugin config.
type settings struct {
	User             string
	Prefix           string
	Group            string
	Size             int
	Spacing          int
	SkipRecentDays   int
	FamiliarShare    float64
	Public           bool
	LastfmUser       string
	ListenBrainzUser string
	SimilarSource    string
	LastfmAPIKey     string
	DailyMixCount    int
	BuildDaily       bool
	BuildDiscover    bool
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
	case kindLastfm:
		return prefix + "Daily Mixes and Discover"
	}
	return prefix + j.Kind
}

func (j mixJob) description() string {
	switch j.Kind {
	case kindOnRepeat:
		return "Your most played tracks of the last 30 days."
	case kindForgotten:
		return "Tracks you loved, starred or played a lot, but haven't played in 3 months or more."
	case kindTimeCapsule:
		return "What you played most around this time of year in earlier years."
	case kindMood:
		return fmt.Sprintf("Tracks tagged mood:%s, mixing artists you play with ones you rarely hear.", j.Mood)
	}
	return ""
}

// buildJob computes the playlists for one job. It never writes anything.
func buildJob(j mixJob, cfg settings, now time.Time) ([]builtMix, error) {
	if j.Kind == kindLastfm {
		return buildDailyMixes(similaritySource(cfg), matchExternal(cfg.User), gatherSeeds(cfg, now),
			dailyMixParams{Count: cfg.DailyMixCount, Size: cfg.Size, Spacing: cfg.Spacing, FamiliarShare: 0.5,
				Prefix: cfg.Prefix, BuildDaily: cfg.BuildDaily, BuildDiscover: cfg.BuildDiscover}, now)
	}
	songs, err := buildMix(j, cfg, now)
	if err != nil {
		return nil, err
	}
	return []builtMix{{Name: j.name(cfg.Prefix), Description: j.description(), Songs: songs}}, nil
}

func similaritySource(cfg settings) musicSource {
	if cfg.SimilarSource == "lastfm" && cfg.LastfmAPIKey != "" {
		return lastfm{apiKey: cfg.LastfmAPIKey, user: cfg.LastfmUser}
	}
	return deezer{}
}

// gatherSeeds collects ranked artist lists from every history source that is
// set up. A source that fails is logged and left out, never fatal.
func gatherSeeds(cfg settings, now time.Time) [][]string {
	var lists [][]string
	add := func(what string, names []string, err error) {
		if err != nil {
			logf("Daily Mixes: skipping %s: %v", what, err)
			return
		}
		logf("Daily Mixes: %d artists from %s", len(names), what)
		lists = append(lists, names)
	}
	remote := func(what string, src seedSource, period string) {
		as, err := src.TopArtists(period, maxSeeds)
		add(what, extNames(as), err)
	}
	if cfg.ListenBrainzUser != "" {
		lb := listenbrainz{user: cfg.ListenBrainzUser}
		remote("ListenBrainz (last month)", lb, "1month")
		remote("ListenBrainz (last 3 months)", lb, "3month")
	}
	if cfg.LastfmUser != "" && cfg.LastfmAPIKey != "" {
		lf := lastfm{apiKey: cfg.LastfmAPIKey, user: cfg.LastfmUser}
		remote("Last.fm (last month)", lf, "1month")
		remote("Last.fm (last 3 months)", lf, "3month")
	}
	recent, err := localTopArtists(cfg.User, 90, now.Unix())
	add("Navidrome plays (last 90 days)", recent, err)
	frequent, err := frequentAlbumArtists(cfg.User)
	add("Navidrome's most played albums", frequent, err)
	return lists
}

// buildMix computes a single-playlist mix's tracks.
func buildMix(j mixJob, cfg settings, now time.Time) ([]song, error) {
	nowUnix := now.Unix()
	r := dailyRand(now, j.name(""))
	switch j.Kind {
	case kindOnRepeat:
		// Widen the window when recent history is thin.
		var plays []string
		window := 0
		for _, days := range []int{30, 90, 365} {
			p, err := scrobbleTrackIDs(cfg.User, nowUnix-int64(days)*day, nowUnix)
			if err != nil {
				return nil, err
			}
			plays, window = p, days
			if len(countPlays(plays)) >= cfg.Size {
				break
			}
		}
		counts := countPlays(plays)
		top := topByCount(counts, 2, cfg.Size*2)
		if len(top) < cfg.Size {
			top = topByCount(counts, 1, cfg.Size*2) // sparse history: count single plays too
		}
		songs, err := songsByID(cfg.User, top)
		if err != nil {
			return nil, err
		}
		logf("On Repeat: %d plays of %d tracks in the last %d days, %d tracks found in the library", len(plays), len(counts), window, len(songs))
		return firstN(spaceArtists(capPerArtist(songs, 5), 3), cfg.Size), nil

	case kindForgotten:
		all, err := allSongs(cfg.User)
		if err != nil {
			return nil, err
		}
		var cands []song
		for _, s := range all {
			if isForgottenFavourite(s, nowUnix, 3, 90) {
				cands = append(cands, s)
			}
		}
		logf("Forgotten Favourites: %d tracks in the library, %d liked but not played for 90+ days", len(all), len(cands))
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
		logf("Time Capsule: %d plays around this date in earlier years, %d tracks found in the library", len(plays), len(songs))
		return firstN(spaceArtists(firstN(capPerArtist(songs, 3), cfg.Size), cfg.Spacing), cfg.Size), nil

	case kindMood:
		pool, err := songsWithTag(cfg.User, "mood:"+j.Mood)
		if err != nil {
			return nil, err
		}
		logf("Mood %s: %d tracks tagged mood:%s", j.Mood, len(pool), j.Mood)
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

func logf(format string, args ...any) {
	pdk.Log(pdk.LogInfo, "AI Daily Mixes: "+fmt.Sprintf(format, args...))
}
