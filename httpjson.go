package main

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/navidrome/navidrome/plugins/pdk/go/host"
	"github.com/navidrome/navidrome/plugins/pdk/go/pdk"
)

// errRetry marks an API error worth retrying after a short pause (rate limit).
type errRetry struct{ error }

// cachedGetJSON GETs url and decodes its JSON body into out, keeping the raw
// body in the plugin's key-value store for ttl seconds so later rebuilds
// skip the call. apiErr turns an error reported inside a 200 body into a Go
// error (wrap it in errRetry to retry after a pause).
func cachedGetJSON(service, cacheKey, url string, ttl int64, out any, apiErr func([]byte) error) error {
	if raw, ok, err := host.KVStoreGet(cacheKey); err == nil && ok {
		if json.Unmarshal(raw, out) == nil {
			return nil
		}
	}
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Duration(attempt) * 2 * time.Second)
		}
		resp, err := host.HTTPSend(host.HTTPRequest{
			Method: "GET", URL: url, TimeoutMs: 20_000,
			Headers: map[string]string{"User-Agent": "AI-Daily-Mixes-Navidrome-Plugin/1.0 (+https://github.com/RFLundgren/AI_Daily_Mixes_Plugin)"},
		})
		if err != nil {
			return fmt.Errorf("%s: %w", service, err)
		}
		if apiErr != nil {
			if err := apiErr(resp.Body); err != nil {
				if _, retry := err.(errRetry); retry {
					lastErr = err
					continue
				}
				return fmt.Errorf("%s: %w", service, err)
			}
		}
		if resp.StatusCode == 204 { // e.g. ListenBrainz stats not computed yet
			return nil
		}
		if resp.StatusCode == 429 || resp.StatusCode >= 500 {
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			continue
		}
		if resp.StatusCode != 200 {
			return fmt.Errorf("%s: HTTP %d", service, resp.StatusCode)
		}
		if err := json.Unmarshal(resp.Body, out); err != nil {
			return fmt.Errorf("%s: parsing response: %w", service, err)
		}
		if err := host.KVStoreSetWithTTL(cacheKey, resp.Body, ttl); err != nil {
			pdk.Log(pdk.LogDebug, fmt.Sprintf("AI Daily Mixes: caching %s: %v", cacheKey, err))
		}
		return nil
	}
	return fmt.Errorf("%s: %w", service, lastErr)
}
