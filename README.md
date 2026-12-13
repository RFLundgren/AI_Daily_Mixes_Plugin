# AI Daily Mixes (Navidrome plugin)

Builds personalised mixes from your own listening and the AI mood tags written by the
[AI Auto-Tagging plugin](https://github.com/RFLundgren/AI-Auto-Tagging-Plugin), and saves them as
ordinary Navidrome playlists that refresh on a schedule. Because they are plain playlists, they show
up in the Navidrome web UI and in every Subsonic app (Cirque on Android and desktop, and others)
with no app changes.

## Mixes (v0.1)

| Playlist | What's in it | Built from |
|---|---|---|
| Mix · On Repeat | Your most played tracks of the last 30 days | Play history |
| Mix · Forgotten Favourites | Starred, rated 4+ or played 5+ times, but not played in 6 months | Play counts, stars, ratings |
| Mix · Time Capsule | What you played most within 3 weeks of today's date in the last 5 years | Play history |
| Mix · Chill, Mix · Energetic, ... | One mix per mood: about 60% tracks you play (weighted to artists you play most) and 40% you've never played, skipping anything played in the last 2 days | `mood:` AI tags |

Every mix keeps the same artist at least 8 tracks apart where it can, never plays the same album
twice in a row, and caps how many tracks one artist gets. Mixes are reshuffled once a day (the same
day always gives the same mix). If a mix finds too few tracks (for example no play history yet), its
existing playlist is left as it is.

Refreshing replaces the songs of the existing playlist instead of making a new one, so its ID, and
any pin or offline download in your app, stays the same.

Planned next: Daily Mix 1-4 and "Discover from your library", seeded from your Last.fm history and
widened with Last.fm similar artists, matched to tracks you own.

## Requirements

- The `navidrome-experimental` fork (for `getSongsByUserTag`), with the AI Auto-Tagging plugin
  installed for the mood mixes. The play-history mixes work without it.
- Navidrome's own play history (scrobbles) for On Repeat and Time Capsule. Navidrome only records
  plays from the date it started keeping history, so Time Capsule fills in over time.

## Settings

Library user (owner of the mixes), refresh schedule (default 05:00 daily, after the tagging scan),
which mixes to build, which moods, playlist name prefix, tracks per mix, artist spacing, familiar
share, skip-recently-played days, and whether the mixes are public. The **Rebuild Mixes Now** action
rebuilds everything straight away.

## Build

```
tinygo build -no-debug -target wasip1 -buildmode=c-shared -o plugin.wasm .
zip ai-daily-mixes.ndp manifest.json plugin.wasm
```

`go.mod` expects the fork checked out next to this repo as `../navidrome-experimental`. Bump the
version in `manifest.json` for each build: Navidrome only reloads the manifest when it changes.
