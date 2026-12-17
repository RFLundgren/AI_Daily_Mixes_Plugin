# AI Daily Mixes (Navidrome plugin)

Builds personalised mixes from your own listening and the AI mood tags written by the
[AI Auto-Tagging plugin](https://github.com/RFLundgren/AI-Auto-Tagging-Plugin), and saves them as
ordinary Navidrome playlists that refresh on a schedule. Because they are plain playlists, they show
up in the Navidrome web UI and in every Subsonic app (Cirque on Android and desktop, and others)
with no app changes.

## Mixes

| Playlist | What's in it | Built from |
|---|---|---|
| Mix · Daily Mix 1-4 | Each built around a group of similar artists you listen to: about half their tracks, half tracks by similar artists you own | Your top artists (Navidrome plays and most played albums, plus ListenBrainz or Last.fm if set), similar artists from Deezer |
| Mix · Discover | Tracks you own but have never played, by artists similar to your favourites. Changes weekly | Similar artists from Deezer |
| Mix · On Repeat | Your most played tracks of the last 30 days (widens to 90 or 365 days when history is thin) | Play history |
| Mix · Forgotten Favourites | Starred, rated 4+ or played 3+ times, but not played in 3 months | Play counts, stars, ratings |
| Mix · Time Capsule | What you played most within 3 weeks of today's date in the last 5 years | Play history |
| Mix · Chill, Mix · Energetic, ... | One mix per mood: about 60% tracks you play (weighted to artists you play most) and 40% you've never played, skipping anything played in the last 2 days | `mood:` AI tags |

Every mix keeps the same artist at least 8 tracks apart where it can, never plays the same album
twice in a row, and caps how many tracks one artist gets. Mixes are reshuffled once a day (the same
day always gives the same mix). If a mix finds too few tracks (for example no play history yet), its
existing playlist is left as it is.

Refreshing replaces the songs of the existing playlist instead of making a new one, so its ID, and
any pin or offline download in your app, stays the same.

Similar artists and their top tracks come from Deezer's public API, which is free and needs no
key. Results are matched to your library with Navidrome's own matcher (ISRC, then fuzzy title and
artist), so only music you own appears. Responses are cached for up to a week, so daily rebuilds make
few calls.

To let listening outside Navidrome (for example Tidal) shape the Daily Mixes, set a ListenBrainz
username: ListenBrainz is free and can import your Last.fm history. Last.fm itself is still supported,
but since December 2026 Last.fm refuses API reads (error 33) unless the key's account has Last.fm Pro.

## Requirements

- The `navidrome-experimental` fork (for `getSongsByUserTag`), with the AI Auto-Tagging plugin
  installed for the mood mixes. The play-history mixes work without it.
- Navidrome's own play history (scrobbles) for On Repeat and Time Capsule. Navidrome only records
  plays from the date it started keeping history, so Time Capsule fills in over time.

## Settings

Library user (owner of the mixes), ListenBrainz username (optional), similar-artist source
(Deezer or Last.fm), Last.fm username and API key (optional, need Last.fm Pro), number of Daily Mixes, refresh schedule (default 05:00 daily, after the tagging scan),
which mixes to build, which moods, playlist name prefix, the playlist group, tracks per mix, artist spacing, familiar
share, skip-recently-played days, and whether the mixes are public. The **Rebuild Mixes Now** action
rebuilds everything straight away.

**Playlist groups.** On a Navidrome that has playlist groups (the experimental fork), new mix playlists are filed
in the group named in **Playlist Group** (default `Daily Mixes`; type `none` for no group). It only applies when a playlist
is first created. Each refresh finds the existing mix by name wherever you have moved it and replaces its songs in
place, and it never sends a group for an existing playlist, so a playlist you moved stays where you put it. Other
servers ignore the setting.

## Install

Download `ai-daily-mixes.ndp` from the repo root (it is rebuilt and committed with every change) and
put it in Navidrome's plugins folder, or upload it on the Plugins page.

## Build

Needs Go 1.26 and TinyGo 0.45. `go.mod` replaces the PDK with your fork, expected next to this repo:

```
<parent folder>/
  AI Daily Mixes Plugin/      (this repo)
  navidrome-experimental/     (RFLundgren/navidrome_experimental)
```

If your fork lives elsewhere, change the `replace` line at the bottom of `go.mod`. Then:

```
go test ./...
tinygo build -no-debug -target wasip1 -buildmode=c-shared -o plugin.wasm .
```

and zip `manifest.json` and `plugin.wasm` into `ai-daily-mixes.ndp` (both at the zip root). On
Windows PowerShell:

```
Compress-Archive -Force -Path manifest.json, plugin.wasm -DestinationPath ai-daily-mixes.zip
Move-Item -Force ai-daily-mixes.zip ai-daily-mixes.ndp
```

Bump `version` in `manifest.json` for each build: Navidrome only reloads the manifest when it changes.
