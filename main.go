// AI Daily Mixes plugin for Navidrome.
//
// Builds personalised mixes from your play history and the mood tags written
// by the AI Auto-Tagging plugin, and saves them as ordinary playlists that
// are refreshed on a schedule. Because they are plain playlists, they show up
// in the Navidrome web UI and in any Subsonic client (Cirque and others).
//
// Build with:
//
//	tinygo build -no-debug -target wasip1 -buildmode=c-shared -o plugin.wasm .
package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/navidrome/navidrome/plugins/pdk/go/action"
	"github.com/navidrome/navidrome/plugins/pdk/go/host"
	"github.com/navidrome/navidrome/plugins/pdk/go/lifecycle"
	"github.com/navidrome/navidrome/plugins/pdk/go/pdk"
	"github.com/navidrome/navidrome/plugins/pdk/go/scheduler"
	"github.com/navidrome/navidrome/plugins/pdk/go/taskworker"
)

const (
	scheduleID = "ai-daily-mixes-refresh"
	mixQueue   = "ai-daily-mixes-build"

	actionRebuild = "rebuildMixes"

	defaultCron           = "0 5 * * *"
	defaultUser           = "admin"
	defaultPrefix         = "Mix · "
	defaultSize           = 50
	defaultSpacing        = 8
	defaultSkipRecentDays = 2
	defaultFamiliarPct    = 60
	defaultMoods          = "chill, energetic, happy, melancholy, party"
	defaultDailyMixCount  = 4
)

var defaultEnabled = []string{enableDaily, enableDiscover, kindOnRepeat, kindForgotten, kindTimeCapsule, kindMood}

func init() {
	p := &plugin{}
	lifecycle.Register(p)
	scheduler.Register(p)
	taskworker.Register(p)
	action.Register(p)
}

type plugin struct{}

func (p *plugin) OnInit() error {
	if err := host.TaskCreateQueue(mixQueue, host.QueueConfig{
		Concurrency: 1, MaxRetries: 2, BackoffMs: 30_000,
	}); err != nil {
		pdk.Log(pdk.LogDebug, fmt.Sprintf("AI Daily Mixes: queue not (re)created: %v", err))
	}
	cron := configString("cron", defaultCron)
	if _, err := host.SchedulerScheduleRecurring(cron, "", scheduleID); err != nil {
		return fmt.Errorf("scheduling refresh: %w", err)
	}
	pdk.Log(pdk.LogInfo, fmt.Sprintf("AI Daily Mixes: scheduled refresh with cron %q", cron))
	return nil
}

func (p *plugin) OnCallback(req scheduler.SchedulerCallbackRequest) error {
	if req.ScheduleID != scheduleID {
		return nil
	}
	n, err := enqueueAll()
	if err == nil {
		pdk.Log(pdk.LogInfo, fmt.Sprintf("AI Daily Mixes: queued %d mixes", n))
	}
	return err
}

func (p *plugin) OnAction(req action.ActionRequest) (string, error) {
	if req.Name != actionRebuild {
		return "", fmt.Errorf("unknown action %q", req.Name)
	}
	n, err := enqueueAll()
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Queued %d mixes. They rebuild one after another in the background; check the server log for progress.", n), nil
}

func (p *plugin) OnTaskExecute(req taskworker.TaskExecuteRequest) (string, error) {
	var job mixJob
	if err := json.Unmarshal(req.Payload, &job); err != nil {
		return "", fmt.Errorf("bad mix job: %w", err)
	}
	return runJob(job, loadSettings(), time.Now())
}

// jobs lists every mix the settings turn on.
func jobs() []mixJob {
	var out []mixJob
	lastfmQueued := false
	for _, kind := range configList("enabledMixes", defaultEnabled) {
		if kind == enableDaily || kind == enableDiscover {
			if configString("lastfmUser", "") == "" || configString("lastfmApiKey", "") == "" {
				if !lastfmQueued {
					pdk.Log(pdk.LogWarn, "AI Daily Mixes: Daily Mixes and Discover are on, but the Last.fm username or API key is not set - skipping them")
				}
				lastfmQueued = true
				continue
			}
			if !lastfmQueued {
				out = append(out, mixJob{Kind: kindLastfm})
				lastfmQueued = true
			}
			continue
		}
		if kind == kindMood {
			for _, m := range parseList(configString("moods", defaultMoods)) {
				out = append(out, mixJob{Kind: kindMood, Mood: m})
			}
			continue
		}
		out = append(out, mixJob{Kind: kind})
	}
	return out
}

func enqueueAll() (int, error) {
	js := jobs()
	for _, j := range js {
		payload, _ := json.Marshal(j)
		if _, err := host.TaskEnqueue(mixQueue, payload); err != nil {
			return 0, fmt.Errorf("queueing %s: %w", j.name(""), err)
		}
	}
	return len(js), nil
}

func runJob(job mixJob, cfg settings, now time.Time) (string, error) {
	mixes, err := buildJob(job, cfg, now)
	if err != nil {
		return "", fmt.Errorf("building %s: %w", job.name(""), err)
	}
	var results []string
	for _, m := range mixes {
		// Too few tracks (e.g. no play history yet): leave the old playlist
		// as it is rather than replace it with an empty or near-empty one.
		if len(m.Songs) < minTracks(cfg.Size) {
			results = append(results, fmt.Sprintf("skipped %q, only %d tracks found (needs %d)", m.Name, len(m.Songs), minTracks(cfg.Size)))
			continue
		}
		comment := fmt.Sprintf("%s Built by AI Daily Mixes on %s.", m.Description, now.Format("2 Jan 2006"))
		if err := savePlaylist(cfg.User, m.Name, comment, ids(m.Songs), cfg.Public); err != nil {
			return "", fmt.Errorf("saving %q: %w", m.Name, err)
		}
		results = append(results, fmt.Sprintf("saved %q with %d tracks", m.Name, len(m.Songs)))
	}
	msg := "AI Daily Mixes: " + strings.Join(results, "; ")
	pdk.Log(pdk.LogInfo, msg)
	return msg, nil
}

func minTracks(size int) int {
	return max(5, size/5)
}

func loadSettings() settings {
	enabled := configList("enabledMixes", defaultEnabled)
	return settings{
		User:           configString("libraryUser", defaultUser),
		Prefix:         configString("namePrefix", defaultPrefix),
		Size:           int(configInt("mixSize", defaultSize)),
		Spacing:        int(configInt("artistSpacing", defaultSpacing)),
		SkipRecentDays: int(configInt("skipRecentDays", defaultSkipRecentDays)),
		FamiliarShare:  float64(configInt("familiarPercent", defaultFamiliarPct)) / 100,
		Public:         configBool("publicPlaylists", false),
		LastfmUser:     configString("lastfmUser", ""),
		LastfmAPIKey:   configString("lastfmApiKey", ""),
		DailyMixCount:  int(configInt("dailyMixCount", defaultDailyMixCount)),
		BuildDaily:     slices.Contains(enabled, enableDaily),
		BuildDiscover:  slices.Contains(enabled, enableDiscover),
	}
}

func configString(key, def string) string {
	if v, ok := host.ConfigGet(key); ok && v != "" {
		return v
	}
	return def
}

func configInt(key string, def int64) int64 {
	if v, ok := host.ConfigGetInt(key); ok {
		return v
	}
	return def
}

func configBool(key string, def bool) bool {
	if v, ok := host.ConfigGet(key); ok && v != "" {
		return v == "true"
	}
	return def
}

func configList(key string, def []string) []string {
	raw, ok := host.ConfigGet(key)
	if !ok || raw == "" {
		return def
	}
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return def
	}
	return out
}

func main() {}
