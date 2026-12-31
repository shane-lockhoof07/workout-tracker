package ai

import "testing"

func TestOllamaIsAKind(t *testing.T) {
	if !ValidKind(KindOllama) || ValidKind("mystery") {
		t.Error("ollama must be a valid kind, and only known kinds")
	}
	if !ValidEffort("none") {
		t.Error(`"none" turns a local model's thinking off`)
	}
}

// Someone at the screen goes ahead of the unattended weekly work.
func TestHubPriority(t *testing.T) {
	for route, want := range map[string]string{"week": "interactive", "chat": "interactive",
		"onboard": "interactive", "block": "interactive", "meal": "interactive", "assessment": "bulk",
		"revision": "bulk", "prediction": "bulk",
		"week" + Background: "bulk"} {
		if got := HubPriority(route); got != want {
			t.Errorf("%s: got %s, want %s", route, got, want)
		}
	}
}
