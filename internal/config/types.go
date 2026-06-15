// Package config provides configuration management for github-radar.
package config

import (
	"fmt"

	"gopkg.in/yaml.v3"
)

// Config represents the complete github-radar configuration.
type Config struct {
	GitHub         GithubConfig         `yaml:"github"`
	Otel           OtelConfig           `yaml:"otel"`
	Discovery      DiscoveryConfig      `yaml:"discovery"`
	Scoring        ScoringConfig        `yaml:"scoring"`
	Classification ClassificationConfig `yaml:"classification"`
	Collector      CollectorConfig      `yaml:"collector"`
	Exclusions     []string             `yaml:"exclusions"`
	Repositories   []TrackedRepo        `yaml:"repositories"`
}

type CollectorConfig struct {
	GHArchive            GHArchiveConfig `yaml:"gharchive"`
	FallbackThresholdPct float64         `yaml:"fallback_threshold_pct"`
}

type GHArchiveConfig struct {
	Enabled     bool   `yaml:"enabled"`
	BaseURL     string `yaml:"base_url"`
	HTTPTimeout string `yaml:"http_timeout"`
}

// TrackedRepo represents a repository being tracked with its categories.
// Supports YAML unmarshalling from both a simple string ("owner/repo")
// and a full object ({repo: "owner/repo", categories: [...]}).
type TrackedRepo struct {
	Repo       string   `yaml:"repo"`
	Categories []string `yaml:"categories"`
}

// UnmarshalYAML implements yaml.Unmarshaler so that TrackedRepo can be
// parsed from either a bare string or a mapping node.
func (t *TrackedRepo) UnmarshalYAML(value *yaml.Node) error {
	// Simple string: "owner/repo"
	if value.Kind == yaml.ScalarNode {
		t.Repo = value.Value
		t.Categories = nil
		return nil
	}

	// Full object: {repo: ..., categories: [...]}
	type plain TrackedRepo // avoid recursion
	var p plain
	if err := value.Decode(&p); err != nil {
		return err
	}
	*t = TrackedRepo(p)
	return nil
}

// GithubConfig contains GitHub API settings.
type GithubConfig struct {
	Token     string `yaml:"token"`
	RateLimit int    `yaml:"rate_limit"`

	// BulkFetchEnabled turns on GraphQL bulk metadata fetch and tiered
	// refresh cadence (T5 / ISI-716). When false, behaviour is the
	// pre-T5 single-interval REST scan.
	BulkFetchEnabled bool `yaml:"bulk_fetch_enabled"`

	// BulkFetchCanaryFullNames optionally restricts the bulk-fetch /
	// tiered path to a subset of repos by `owner/name`. When
	// BulkFetchEnabled is true and this list is non-empty, only listed
	// repos use the new path; all others stay on the legacy REST
	// single-pass path. Used for staged canary rollout (Stage A 10%,
	// Stage B 50%, Stage C 100% = empty list + flag on). Repo names are
	// matched case-insensitively to mirror GitHub's behaviour.
	BulkFetchCanaryFullNames []string `yaml:"bulk_fetch_canary_full_names"`

	// Tiering overrides the default refresh cadence; leave zero to use
	// the plan defaults (500 hot @ 1h, 1500 warm @ 4h, tail cold @ 12h,
	// new-repo window 48h).
	Tiering TieringConfig `yaml:"tiering"`
}

// TieringConfig parameterises the refresh tier classifier.
// All fields default to DefaultTierConfig when zero.
type TieringConfig struct {
	HotN               int `yaml:"hot_n"`
	WarmN              int `yaml:"warm_n"`
	NewRepoWindowHours int `yaml:"new_repo_window_hours"`
	HotIntervalMin     int `yaml:"hot_interval_min"`
	WarmIntervalMin    int `yaml:"warm_interval_min"`
	ColdIntervalMin    int `yaml:"cold_interval_min"`
	NewIntervalMin     int `yaml:"new_interval_min"`
}

// OtelConfig contains OpenTelemetry export settings.
type OtelConfig struct {
	Endpoint       string            `yaml:"endpoint"`
	Headers        map[string]string `yaml:"headers"`
	ServiceName    string            `yaml:"service_name"`
	ServiceVersion string            `yaml:"service_version"`
	FlushTimeout   int               `yaml:"flush_timeout"` // seconds, default 10
	Attributes     map[string]string `yaml:"attributes"`    // additional resource attributes
}

// DiscoveryConfig contains trend discovery settings.
type DiscoveryConfig struct {
	Enabled            bool     `yaml:"enabled"`
	Topics             []string `yaml:"topics"`               // Topics to search for (e.g., kubernetes, ebpf)
	MinStars           int      `yaml:"min_stars"`            // Minimum stars filter (default: 100)
	MaxAgeDays         int      `yaml:"max_age_days"`         // Maximum repo age in days (0 = no limit)
	AutoTrackThreshold float64  `yaml:"auto_track_threshold"` // Growth score threshold for auto-tracking

	// Sources configures discovery sources beyond the default topic
	// search. Each sub-source is feature-flagged and disabled by
	// default; rollout is staged via config alone (no rebuild needed).
	Sources DiscoverySourcesConfig `yaml:"sources"`
}

// DiscoverySourcesConfig groups the per-source discovery sub-configs.
type DiscoverySourcesConfig struct {
	// Orgs is Source (3) of the 4-source funnel: per-org repository
	// search. Catches actively-maintained repos under high-signal
	// orgs (kubernetes, hashicorp, opentelemetry, …).
	Orgs DiscoveryOrgsConfig `yaml:"orgs"`
	// Languages is Source (4): language-pivot search for popular
	// projects pushed within recent windows.
	Languages DiscoveryLanguagesConfig `yaml:"languages"`
	// GHArchive is Source (5): the gharchive.org event-stream firehose
	// (Path C, ISI-950). Hybrid by design — gharchive feeds discovery
	// while the live GitHub API still classifies the candidates.
	//
	// Distinct from CollectorConfig.GHArchive (ISI-815 metrics
	// fallback): same archive origin, different code path and purpose.
	// See docs/configuration.md "Discovery sources — gharchive" for
	// the migration note.
	GHArchive DiscoveryGHArchiveConfig `yaml:"gharchive"`
}

// DiscoveryOrgsConfig configures org-scoped repository search.
type DiscoveryOrgsConfig struct {
	Enabled  bool     `yaml:"enabled"`
	Names    []string `yaml:"names"`     // GitHub org logins to search
	MinStars int      `yaml:"min_stars"` // Override Discovery.MinStars; 0 = inherit
}

// DiscoveryLanguagesConfig configures language-pivot repository search.
type DiscoveryLanguagesConfig struct {
	Enabled         bool     `yaml:"enabled"`
	Names           []string `yaml:"names"`             // GitHub language identifiers
	MinStars        int      `yaml:"min_stars"`         // Override Discovery.MinStars; 0 = inherit
	PushWindowsDays []int    `yaml:"push_windows_days"` // pushed:>= windows in days; empty = [7]
}

// DiscoveryGHArchiveConfig configures the gharchive event-stream
// discovery source (Path C, ISI-950). Defaults are populated by
// DefaultConfig and bound-checked by Config.Validate so a partially
// specified block still yields safe values.
type DiscoveryGHArchiveConfig struct {
	// Enabled gates the gharchive event-stream collector. Default
	// false so the source ships dark; flip via config alone for the
	// staged Stage C rollout.
	Enabled bool `yaml:"enabled"`
	// WindowHours is the sliding-window length the collector
	// aggregates per-repo event volume across. Default 24 (matches
	// ISI-950 Stage C acceptance gate). Bound: >= 1.
	WindowHours int `yaml:"window_hours"`
	// TopNPerHour is the per-hour candidate cap surfaced to the
	// classifier. Default 500. Bound: >= 1.
	TopNPerHour int `yaml:"top_n_per_hour"`
	// ActivityFloor is the minimum total event count over the window
	// for a repo to be eligible as a candidate. Default 10.
	// Bound: >= 0 (0 disables the floor — every tracked repo
	// competes for top-N).
	ActivityFloor int `yaml:"activity_floor"`
	// EventTypes overrides the default GitHub event-type filter.
	// Empty falls back to the canonical
	// [WatchEvent, ForkEvent, PushEvent, PullRequestEvent] set.
	EventTypes []string `yaml:"event_types"`
	// MinStarsGate is an optional hard floor on stargazer count for
	// gharchive-discovered candidates. Default 0 — disabled, lets
	// event volume be the sole signal initially per ISI-950 Q3.
	// When non-zero the gate is enforced both pre-hydration (using
	// the cached observation from state.Store) and post-hydration,
	// so flipping it on actually sheds REST hydration cost from
	// cycle 2 onward (ISI-982 follow-up). Bound: >= 0.
	MinStarsGate int `yaml:"min_stars_gate"`
	// MinStarsCacheTTLHours bounds the freshness window for the
	// per-repo stargazer cache consulted by the MinStarsGate
	// prefilter. Entries older than this are ignored and the
	// pipeline falls back to hydrating, so a repo that has since
	// gone viral isn't permanently shadowed by an old low-star
	// reading. Default 168 (7 days) — matches the same order of
	// magnitude as WindowHours. Bound: >= 0 (0 = use default).
	MinStarsCacheTTLHours int `yaml:"min_stars_cache_ttl_hours"`
	// DailyCapWarn is the yellow-signal threshold on candidates
	// emitted per UTC day. The Dynatrace dashboard surfaces a warn
	// state here; emission is NOT paused. Default 4000.
	// Bound: >= 1 and < DailyCapHard.
	DailyCapWarn int `yaml:"daily_cap_warn"`
	// DailyCapHard is the circuit-breaker threshold on candidates
	// emitted per UTC day. When reached, the source pauses emission
	// for the rest of the day to protect classifier capacity.
	// Default 5000. Bound: > DailyCapWarn.
	DailyCapHard int `yaml:"daily_cap_hard"`
}

// ScoringConfig contains growth scoring settings.
type ScoringConfig struct {
	Weights WeightConfig `yaml:"weights"`

	// ClampNegatives suppresses negative velocity/acceleration/raw-score
	// outputs. With it set, star/fork/contributor velocities, star
	// acceleration, and the composite growth_score are floored at 0
	// before they reach state and the OTel exporter. Default true so
	// dashboards stay clean even when dashboard-side tile floors regress
	// (ISI-1026 Option B). Set to false to preserve real deceleration
	// signals in Grail for downstream consumers that want them.
	ClampNegatives bool `yaml:"clamp_negatives"`
}

// WeightConfig contains scoring weight values.
type WeightConfig struct {
	StarVelocity      float64 `yaml:"star_velocity"`
	StarAcceleration  float64 `yaml:"star_acceleration"`
	ForkVelocity      float64 `yaml:"fork_velocity"`
	ReleaseCadence    float64 `yaml:"release_cadence"`
	ContributorGrowth float64 `yaml:"contributor_growth"`
	PRVelocity        float64 `yaml:"pr_velocity"`
	IssueVelocity     float64 `yaml:"issue_velocity"`
}

// ClassificationConfig contains LLM-based repository classification settings.
type ClassificationConfig struct {
	OllamaEndpoint string   `yaml:"ollama_endpoint"`  // Ollama API endpoint
	Model          string   `yaml:"model"`            // LLM model name
	TimeoutMs      int      `yaml:"timeout_ms"`       // Request timeout in milliseconds
	MaxReadmeChars int      `yaml:"max_readme_chars"` // Max README characters to send to LLM
	MinConfidence  float64  `yaml:"min_confidence"`   // Minimum confidence threshold
	Categories     []string `yaml:"categories"`       // Allowed classification categories
	SystemPrompt   string   `yaml:"system_prompt"`    // Go template for system prompt
	UserPrompt     string   `yaml:"user_prompt"`      // Go template for user prompt
	// MaxPerCycle bounds the number of repos classified per daemon
	// cycle so a coordinated reclassify wave (e.g. category-list bump
	// against a 5k active tier) fans out across cycles instead of
	// blocking one tick. Default 750 — matches the post-T5 cycle-burst
	// envelope (ISI-1055).
	//
	// YAML contract: `max_per_cycle` must be >= 1; validate.go rejects 0
	// and negatives at boot. The `<= 0 means unbounded` branch in
	// ClassifyAll is an internal compat path for tests and direct struct
	// construction only — it is unreachable from a loaded config. To
	// effectively disable the cap in production, set a very large value
	// (e.g. 1_000_000).
	MaxPerCycle int `yaml:"max_per_cycle"`

	// OtherEscalationEnabled gates the ISI-1133 two-pass taxonomy-discovery
	// loop: when the first-pass verdict is a high-confidence top-level
	// `other`, a second LLM pass proposes the best NEW domain slug and the
	// proposal is logged for taxonomy review. Default off — turning it on
	// adds one extra LLM call per high-conf `other` repo (~3-6% of corpus),
	// which is only acceptable on the macstudio host.
	OtherEscalationEnabled bool `yaml:"other_escalation_enabled"`

	// OtherEscalationMinConfidence is the first-pass confidence floor that a
	// top-level `other` verdict must clear before escalation fires. Low-conf
	// `other` is a needs_review refusal, not a genuine taxonomy gap, so it is
	// skipped. Default 0.9. Must be in [0,1].
	OtherEscalationMinConfidence float64 `yaml:"other_escalation_min_confidence"`
}

// ConfigError wraps config-related errors with context and hints.
type ConfigError struct {
	Path    string
	Message string
	Hint    string
	Err     error
}

// Error implements the error interface.
func (e *ConfigError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("config %s: %s: %v", e.Path, e.Message, e.Err)
	}
	return fmt.Sprintf("config %s: %s", e.Path, e.Message)
}

// Unwrap returns the underlying error.
func (e *ConfigError) Unwrap() error {
	return e.Err
}

// Verbose returns a detailed error message with hints.
func (e *ConfigError) Verbose() string {
	var result string
	if e.Err != nil {
		result = fmt.Sprintf("Error: config %s: %s\n  Cause: %v", e.Path, e.Message, e.Err)
	} else {
		result = fmt.Sprintf("Error: config %s: %s", e.Path, e.Message)
	}
	if e.Hint != "" {
		result += fmt.Sprintf("\n  Hint: %s", e.Hint)
	}
	return result
}

// DefaultConfig returns a Config with sensible defaults.
func DefaultConfig() *Config {
	return &Config{
		GitHub: GithubConfig{
			RateLimit: 4000,
		},
		Otel: OtelConfig{
			Endpoint:    "",
			ServiceName: "github-radar",
		},
		Discovery: DiscoveryConfig{
			Enabled:            true,
			Topics:             []string{},
			MinStars:           100,
			MaxAgeDays:         90,
			AutoTrackThreshold: 50.0,
			Sources: DiscoverySourcesConfig{
				GHArchive: DiscoveryGHArchiveConfig{
					Enabled:       false,
					WindowHours:   24,
					TopNPerHour:   500,
					ActivityFloor: 10,
					EventTypes: []string{
						"WatchEvent",
						"ForkEvent",
						"PushEvent",
						"PullRequestEvent",
					},
					MinStarsGate:          0,
					MinStarsCacheTTLHours: 168, // 7 days; matches DefaultGHArchiveMinStarsCacheTTL
					DailyCapWarn:          4000,
					DailyCapHard:          5000,
				},
			},
		},
		Scoring: ScoringConfig{
			Weights: WeightConfig{
				StarVelocity:      2.0,
				StarAcceleration:  3.0,
				ForkVelocity:      1.5,
				ReleaseCadence:    1.0,
				ContributorGrowth: 1.5,
				PRVelocity:        1.0,
				IssueVelocity:     0.5,
			},
			ClampNegatives: true,
		},
		Classification: ClassificationConfig{
			OllamaEndpoint: "http://10.0.0.185:11434",
			Model:          "qwen3:1.7b",
			TimeoutMs:      30000,
			MaxReadmeChars: 2000,
			MinConfidence:  0.6,
			MaxPerCycle:    750,

			OtherEscalationEnabled:       false,
			OtherEscalationMinConfidence: 0.9,
			Categories: []string{
				// AI & ML
				"ai-agents",
				"llm-tooling",
				"ai-coding-assistants",
				"mcp-ecosystem",
				"ai-infrastructure",
				"computer-vision",
				"voice-and-audio-ai",
				"mlops",
				"vector-database",
				"rag",
				// Cloud-Native & Infrastructure
				"kubernetes",
				"observability",
				"cloud-native-security",
				"networking",
				"service-mesh",
				"platform-engineering",
				"gitops",
				"infrastructure",
				"container-runtime",
				"wasm",
				// Web & Frontend
				"web-frameworks",
				"frontend-ui",
				"css-and-styling",
				// Mobile & Desktop
				"mobile-development",
				"desktop-apps",
				// Systems & Languages
				"rust-ecosystem",
				"programming-languages",
				"embedded-iot",
				// Security
				"cybersecurity",
				"privacy-tools",
				// Data & Databases
				"databases",
				"data-engineering",
				"data-science",
				// Productivity & Self-Hosted
				"self-hosted",
				"cli-tools",
				"productivity",
				"low-code-automation",
				// Developer Tools & Testing
				"developer-tools",
				"testing",
				// Game Dev & Creative
				"game-development",
				"media-tools",
				// Crypto & Web3
				"blockchain-web3",
				// Robotics
				"robotics",
				// Science & Research
				"bioinformatics",
				"computational-research",
				"datasets",
				// Education & Learning
				"tutorials",
				"learning-paths",
				// Catch-all
				"other",
			},
			SystemPrompt: `You are a GitHub repository classifier for trending open-source projects across all technology domains.
Classify into exactly ONE category from: {{.Categories}}
Pick the most specific category that fits. Use "other" only if no category applies.
Respond ONLY with JSON: {"category": "<name>", "confidence": <0.0-1.0>, "reasoning": "<one sentence>"}`,
			UserPrompt: `Repository: {{.RepoName}}
Description: {{.Description}}
Language: {{.Language}}
Topics: {{.Topics}}
Stars: {{.Stars}} (trend: {{.StarTrend}})
README excerpt:
{{.Readme}}`,
		},
		Exclusions:   []string{},
		Repositories: []TrackedRepo{},
		Collector: CollectorConfig{
			GHArchive: GHArchiveConfig{
				Enabled:     false,
				BaseURL:     "https://data.gharchive.org",
				HTTPTimeout: "60s",
			},
			FallbackThresholdPct: 0.25,
		},
	}
}
