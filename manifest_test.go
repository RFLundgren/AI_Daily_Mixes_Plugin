package main

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

// Navidrome refuses to load a plugin whose permissions are missing a
// companion permission, and the plugin then silently doesn't appear in the
// plugin list. These mirror the checks in the fork's plugins/manifest.go.
func TestManifestPermissionPairs(t *testing.T) {
	raw, err := os.ReadFile("manifest.json")
	require.NoError(t, err)
	var m struct {
		Permissions map[string]json.RawMessage `json:"permissions"`
	}
	require.NoError(t, json.Unmarshal(raw, &m))
	has := func(p string) bool { _, ok := m.Permissions[p]; return ok }
	requires := map[string]string{"subsonicapi": "users", "scrobbleRetriever": "users", "matcher": "library"}
	for p, needs := range requires {
		if has(p) {
			require.True(t, has(needs), "%q permission requires %q", p, needs)
		}
	}
}
