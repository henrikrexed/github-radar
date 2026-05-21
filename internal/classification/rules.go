package classification

import "strings"

// RuleContext holds the inputs a deterministic classification rule may inspect.
// It mirrors the signals already available at LLM-call time so the fallback can
// run inline in ClassifySingle without extra API hops.
type RuleContext struct {
	FullName    string
	Owner       string
	Name        string
	Description string
	Topics      []string
	Language    string
	Readme      string
}

// Rule is one deterministic fallback applied when the LLM either bails to
// "other" or returns an empty category. Rules emit a legacy flat slug that the
// existing LegacyCategoryMap then rolls up to a (category, subcategory) pair
// in the closed v2 taxonomy.
//
// Match must be pure and cheap — rules are scanned linearly on every "other"
// LLM result. First match wins.
type Rule struct {
	Name     string
	Category string
	Match    func(RuleContext) bool
}

// AnyTopic returns a matcher that fires when any of the repo's topics contains
// (case-insensitive substring) one of the listed needles.
func AnyTopic(needles ...string) func(RuleContext) bool {
	lowered := lowerAll(needles)
	return func(ctx RuleContext) bool {
		for _, t := range ctx.Topics {
			tl := strings.ToLower(t)
			for _, n := range lowered {
				if strings.Contains(tl, n) {
					return true
				}
			}
		}
		return false
	}
}

// NameContains returns a matcher that fires when the repo's owner or name
// (case-insensitive) contains any of the listed needles. Matches owner and
// name separately so e.g. "nuxt-content" hits the "nuxt" needle on owner.
func NameContains(needles ...string) func(RuleContext) bool {
	lowered := lowerAll(needles)
	return func(ctx RuleContext) bool {
		o := strings.ToLower(ctx.Owner)
		n := strings.ToLower(ctx.Name)
		for _, x := range lowered {
			if strings.Contains(o, x) || strings.Contains(n, x) {
				return true
			}
		}
		return false
	}
}

// DescContains returns a matcher that fires when the repo description
// (case-insensitive) contains any of the listed needles.
func DescContains(needles ...string) func(RuleContext) bool {
	lowered := lowerAll(needles)
	return func(ctx RuleContext) bool {
		d := strings.ToLower(ctx.Description)
		for _, x := range lowered {
			if strings.Contains(d, x) {
				return true
			}
		}
		return false
	}
}

// ReadmeContains returns a matcher that fires when the README excerpt
// (case-insensitive) contains any of the listed needles.
func ReadmeContains(needles ...string) func(RuleContext) bool {
	lowered := lowerAll(needles)
	return func(ctx RuleContext) bool {
		r := strings.ToLower(ctx.Readme)
		for _, x := range lowered {
			if strings.Contains(r, x) {
				return true
			}
		}
		return false
	}
}

// AnyOf composes matchers with OR semantics.
func AnyOf(ms ...func(RuleContext) bool) func(RuleContext) bool {
	return func(ctx RuleContext) bool {
		for _, m := range ms {
			if m(ctx) {
				return true
			}
		}
		return false
	}
}

func lowerAll(xs []string) []string {
	out := make([]string, len(xs))
	for i, x := range xs {
		out[i] = strings.ToLower(x)
	}
	return out
}

// DefaultRules is the ordered ruleset applied as a fallback when the LLM
// returns "other" or an empty category. Order matters — the more specific
// rules sit above their broader cousins. The category emitted is a legacy
// flat slug consumed by LegacyCategoryMap.
//
// Rationale: ISI-1053 dashboard probe (2026-05-21) showed `other` holding 17%
// of repos with names like `n8n-mcp`, `opentui`, `camunda`, `icu`, etc. that
// fit existing categories cleanly. The qwen3:1.7b classifier bails to `other`
// whenever the README is sparse, but the repo name alone is usually enough to
// route correctly.
var DefaultRules = []Rule{
	// --- AI / LLM / agents ---
	{
		Name:     "mcp-ecosystem.name-or-topic",
		Category: "mcp-ecosystem",
		Match: AnyOf(
			NameContains("-mcp", "mcp-", "/mcp", "mcp/"),
			AnyTopic("mcp", "mcp-server", "mcp-client", "model-context-protocol"),
		),
	},
	{
		Name:     "ai-coding-assistants.topic-or-desc",
		Category: "ai-coding-assistants",
		Match: AnyOf(
			AnyTopic("coding-agent", "code-assistant", "ai-coding", "copilot", "vibe-coding"),
			DescContains("coding assistant", "ai pair programmer", "code completion"),
		),
	},
	{
		Name:     "ai-agents.topic-or-desc",
		Category: "ai-agents",
		Match: AnyOf(
			AnyTopic("agent", "agents", "agentic-ai", "autonomous-agent"),
			DescContains("autonomous agent", "ai agent", "multi-agent"),
		),
	},
	{
		Name:     "llm-tooling.topic-or-desc",
		Category: "llm-tooling",
		Match: AnyOf(
			AnyTopic("llm", "langchain", "ollama", "vllm", "prompt-engineering"),
			DescContains("large language model", "llm framework", "llm wrapper"),
		),
	},
	{
		Name:     "rag.topic-or-desc",
		Category: "rag",
		Match: AnyOf(
			AnyTopic("rag", "retrieval-augmented"),
			DescContains("retrieval-augmented", "retrieval augmented"),
		),
	},
	{
		Name:     "vector-database.topic-or-desc",
		Category: "vector-database",
		Match: AnyOf(
			AnyTopic("vector-database", "embeddings", "vector-search"),
			DescContains("vector database", "vector store"),
		),
	},
	{
		Name:     "voice-and-audio-ai.topic-or-desc",
		Category: "voice-and-audio-ai",
		Match: AnyOf(
			AnyTopic("voice", "speech-recognition", "tts", "text-to-speech", "stt", "whisper", "webrtc"),
			DescContains("voice ai", "voice assistant", "speech recognition", "text to speech", "voice call"),
		),
	},
	{
		Name:     "computer-vision.topic-or-desc",
		Category: "computer-vision",
		Match: AnyOf(
			AnyTopic("computer-vision", "object-detection", "image-segmentation", "stable-diffusion", "diffusion"),
			DescContains("computer vision", "image generation", "image segmentation"),
		),
	},

	// --- Cloud native / infra ---
	{
		Name:     "kubernetes.topic-or-desc",
		Category: "kubernetes",
		Match: AnyOf(
			AnyTopic("kubernetes", "k8s", "helm", "kustomize"),
			DescContains("kubernetes operator", "kubernetes cluster"),
		),
	},
	{
		Name:     "observability.topic-or-desc",
		Category: "observability",
		Match: AnyOf(
			AnyTopic("opentelemetry", "observability", "prometheus", "grafana", "tracing", "ebpf", "metrics"),
			DescContains("opentelemetry", "observability platform", "distributed tracing"),
		),
	},
	{
		Name:     "networking.topic-or-desc",
		Category: "networking",
		Match: AnyOf(
			AnyTopic("vpn", "proxy", "networking", "dns", "ingress"),
			DescContains("vpn", "reverse proxy"),
		),
	},
	{
		Name:     "container-runtime.topic-or-desc",
		Category: "container-runtime",
		Match: AnyOf(
			AnyTopic("docker", "containerd", "podman", "buildah"),
			DescContains("container runtime"),
		),
	},
	{
		Name:     "platform-engineering.topic-or-desc",
		Category: "platform-engineering",
		Match: AnyOf(
			AnyTopic("idp", "internal-developer-platform", "backstage"),
			DescContains("developer platform"),
		),
	},

	// --- Web / frontend ---
	{
		Name:     "web-frameworks.topic-or-desc-or-name",
		Category: "web-frameworks",
		Match: AnyOf(
			NameContains("nuxt", "next-js", "nextjs", "django", "rails", "fastapi", "flask", "remix-run", "svelte-kit"),
			AnyTopic("web-framework", "django", "rails", "fastapi", "flask", "express", "nuxt", "nextjs", "svelte", "remix"),
			DescContains("web framework"),
		),
	},
	{
		Name:     "frontend-ui.topic-or-desc",
		Category: "frontend-ui",
		Match: AnyOf(
			AnyTopic("react", "vue", "svelte", "solid-js", "ui-components", "ui-library", "component-library"),
			DescContains("ui library", "component library", "ui kit"),
		),
	},

	// --- Mobile / desktop ---
	{
		Name:     "mobile-development.topic-or-desc",
		Category: "mobile-development",
		Match: AnyOf(
			AnyTopic("android", "ios", "react-native", "flutter", "swiftui"),
			DescContains("mobile app", "android app", "ios app"),
		),
	},
	{
		Name:     "desktop-apps.topic-or-desc",
		Category: "desktop-apps",
		Match: AnyOf(
			AnyTopic("electron", "tauri", "desktop"),
			DescContains("desktop app", "cross-platform desktop"),
		),
	},

	// --- Systems / languages ---
	{
		Name:     "rust-ecosystem.topic-or-lang",
		Category: "rust-ecosystem",
		Match: func(ctx RuleContext) bool {
			for _, t := range ctx.Topics {
				tl := strings.ToLower(t)
				if tl == "rust" || strings.Contains(tl, "rust-") || strings.Contains(tl, "-rust") {
					return true
				}
			}
			return strings.EqualFold(ctx.Language, "Rust") && DescContains("library", "crate", "cargo")(ctx)
		},
	},
	{
		Name:     "programming-languages.topic-or-desc",
		Category: "programming-languages",
		Match: AnyOf(
			AnyTopic("compiler", "interpreter", "programming-language", "transpiler"),
			DescContains("programming language", "compiler", "interpreter", "transpiler"),
		),
	},
	{
		Name:     "embedded-iot.topic-or-desc",
		Category: "embedded-iot",
		Match: AnyOf(
			AnyTopic("embedded", "iot", "esp32", "arduino", "raspberry-pi", "firmware"),
			DescContains("embedded system", "firmware", "iot device"),
		),
	},

	// --- Security ---
	{
		Name:     "cybersecurity.topic-or-desc",
		Category: "cybersecurity",
		Match: AnyOf(
			AnyTopic("security", "pentesting", "vulnerability", "ctf", "exploit", "infosec"),
			DescContains("vulnerability scanner", "penetration testing", "security audit"),
		),
	},
	{
		Name:     "privacy-tools.topic-or-desc",
		Category: "privacy-tools",
		Match: AnyOf(
			AnyTopic("privacy", "anonymity", "encryption"),
			DescContains("privacy-focused", "end-to-end encryption", "anonymity"),
		),
	},

	// --- Data ---
	{
		Name:     "databases.topic-or-desc",
		Category: "databases",
		Match: AnyOf(
			AnyTopic("database", "sqlite", "postgresql", "mysql", "redis", "kv-store", "olap"),
			DescContains("database engine", "sql database", "key-value store"),
		),
	},
	{
		Name:     "data-engineering.topic-or-desc",
		Category: "data-engineering",
		Match: AnyOf(
			AnyTopic("etl", "data-pipeline", "data-engineering", "airflow", "spark", "dbt"),
			DescContains("data pipeline", "etl"),
		),
	},
	{
		Name:     "data-science.topic-or-desc",
		Category: "data-science",
		Match: AnyOf(
			AnyTopic("data-science", "jupyter", "pandas", "scikit-learn"),
			DescContains("data science"),
		),
	},

	// --- Productivity / self-hosted ---
	{
		Name:     "self-hosted.topic-or-desc",
		Category: "self-hosted",
		Match: AnyOf(
			AnyTopic("selfhosted", "self-hosted", "homelab"),
			DescContains("self-hosted", "self hosted", "self-host"),
		),
	},
	{
		Name:     "cli-tools.name-or-topic-or-desc",
		Category: "cli-tools",
		Match: AnyOf(
			NameContains("-cli", "cli-"),
			AnyTopic("cli", "terminal", "tui", "command-line"),
			DescContains("command-line tool", "command line tool", "cli tool", "terminal ui", "tui "),
		),
	},
	{
		Name:     "low-code-automation.topic-or-desc",
		Category: "low-code-automation",
		Match: AnyOf(
			AnyTopic("workflow", "low-code", "no-code", "automation", "n8n", "zapier"),
			DescContains("workflow automation", "no-code platform", "low-code platform", "automation platform"),
		),
	},
	{
		Name:     "productivity.fallback",
		Category: "productivity",
		Match: AnyOf(
			AnyTopic("productivity", "notes", "rss", "task-management", "knowledge-base"),
			DescContains("note-taking", "rss reader", "task management", "knowledge base"),
		),
	},

	// --- Developer tools / testing ---
	{
		Name:     "testing.topic-or-desc",
		Category: "testing",
		Match: AnyOf(
			AnyTopic("testing", "test-framework", "e2e", "load-testing"),
			DescContains("testing framework", "test runner", "load testing"),
		),
	},
	{
		Name:     "developer-tools.broad-fallback",
		Category: "developer-tools",
		Match: AnyOf(
			AnyTopic("developer-tools", "devtools", "developer-experience", "build-tool", "linter", "formatter", "debugger"),
			DescContains("developer tool", "developer experience", "build tool", "linter", "formatter", "debugger"),
			NameContains("devtool"),
		),
	},

	// --- Creative ---
	{
		Name:     "game-development.topic-or-desc",
		Category: "game-development",
		Match: AnyOf(
			AnyTopic("game", "gamedev", "godot", "unity", "unreal"),
			DescContains("game engine", "game development"),
		),
	},
	{
		Name:     "media-tools.topic-or-desc",
		Category: "media-tools",
		Match: AnyOf(
			AnyTopic("video", "audio", "ffmpeg", "media", "image-editing", "pdf"),
			DescContains("video editor", "audio editor", "media player", "pdf"),
		),
	},

	// --- Crypto / web3 ---
	{
		Name:     "blockchain-web3.topic-or-desc",
		Category: "blockchain-web3",
		Match: AnyOf(
			AnyTopic("blockchain", "ethereum", "solana", "web3", "defi", "crypto", "trading-bot"),
			DescContains("blockchain", "smart contract", "crypto wallet", "trading bot", "crypto tax"),
		),
	},

	// --- Robotics ---
	{
		Name:     "robotics.topic-or-desc",
		Category: "robotics",
		Match: AnyOf(
			AnyTopic("robotics", "ros", "ros2"),
			DescContains("robotics framework", "robot operating system"),
		),
	},
}

// ApplyRules walks the ordered ruleset and returns the first matching category.
// Returns "" when no rule matches — in that case the caller should keep the
// original LLM verdict (i.e. let the repo stay in "other" as a true catch-all).
func ApplyRules(ctx RuleContext, rules []Rule) (category, ruleName string) {
	for _, r := range rules {
		if r.Match(ctx) {
			return r.Category, r.Name
		}
	}
	return "", ""
}

// shouldApplyRules returns true when the LLM verdict is sparse enough that the
// deterministic fallback should run. Triggers on empty/unknown category, on
// the literal "other" sink, and on any sub-min-confidence verdict that the
// pipeline would have flagged needs_review anyway.
func shouldApplyRules(llmCategory string, llmConfidence, minConfidence float64) bool {
	if llmCategory == "" || strings.EqualFold(llmCategory, "other") {
		return true
	}
	if llmConfidence < minConfidence {
		return true
	}
	return false
}
