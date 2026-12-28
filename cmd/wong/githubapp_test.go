package main

import (
	"slices"
	"testing"
)

func TestTheAppAsksForTheEventsTheServerTakes(t *testing.T) {
	m := appManifest("wong", "https://wong.example", "http://127.0.0.1:1", false)
	events, allowed := m["default_events"].([]string), m["default_permissions"].(map[string]string)
	for event, permission := range map[string]string{"push": "contents", "pull_request": "pull_requests", "issues": "issues"} {
		if !slices.Contains(events, event) || allowed[permission] != "read" {
			t.Errorf("the app does not hear of %s: events %v, permissions %v", event, events, allowed)
		}
	}
}
