package classification

import (
	"strings"
	"testing"
)

func TestShouldEscalateOther(t *testing.T) {
	const threshold = 0.9
	tests := []struct {
		name       string
		enabled    bool
		category   string
		confidence float64
		want       bool
	}{
		{"high-conf other escalates", true, "other", 0.95, true},
		{"exactly-at-threshold other escalates", true, "other", 0.9, true},
		{"OTHER case-insensitive escalates", true, "OTHER", 0.91, true},
		{"low-conf other does not escalate", true, "other", 0.6, false},
		{"just-below-threshold other does not escalate", true, "other", 0.89, false},
		{"high-conf non-other does not escalate", true, "kubernetes", 0.99, false},
		{"empty category does not escalate", true, "", 0.99, false},
		{"gate off never escalates", false, "other", 0.99, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := shouldEscalateOther(tt.enabled, tt.category, tt.confidence, threshold)
			if got != tt.want {
				t.Errorf("shouldEscalateOther(%v, %q, %.2f, %.2f) = %v, want %v",
					tt.enabled, tt.category, tt.confidence, threshold, got, tt.want)
			}
		})
	}
}

func TestNormalizeSlug(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"game-engine", "game-engine"},
		{"Game Engine", "game-engine"},
		{"  Home_Automation  ", "home-automation"},
		{"3D/graphics", "3d-graphics"},
		{"AI--Agents", "ai-agents"},
		{"weird!!chars@@here", "weirdcharshere"},
		{"--leading-trailing--", "leading-trailing"},
		{"", ""},
	}
	for _, tt := range tests {
		if got := normalizeSlug(tt.in); got != tt.want {
			t.Errorf("normalizeSlug(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestIsRefusalSlug(t *testing.T) {
	for _, s := range []string{"other", "misc", "general", "uncategorized", "unknown", "none"} {
		if !isRefusalSlug(s) {
			t.Errorf("isRefusalSlug(%q) = false, want true", s)
		}
	}
	for _, s := range []string{"game-engine", "bioinformatics", "robotics"} {
		if isRefusalSlug(s) {
			t.Errorf("isRefusalSlug(%q) = true, want false", s)
		}
	}
}

func TestBuildDiscoveryPrompt(t *testing.T) {
	out, err := BuildDiscoveryPrompt(PromptData{
		RepoName: "octo/thing",
		Language: "Rust",
		Readme:   "a novel thing",
	})
	if err != nil {
		t.Fatalf("BuildDiscoveryPrompt: %v", err)
	}
	if out == "" {
		t.Fatal("discovery prompt is empty")
	}
	for _, want := range []string{"octo/thing", "Rust", "a novel thing"} {
		if !strings.Contains(out, want) {
			t.Errorf("discovery prompt missing %q; got:\n%s", want, out)
		}
	}
}
