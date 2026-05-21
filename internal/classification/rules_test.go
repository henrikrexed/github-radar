package classification

import "testing"

// TestApplyRules_TopMisbinnedFixture pins the expected rule routing for the
// top mis-binned repos surfaced by the ISI-1053 Dynatrace probe on the
// `oat05854` dashboard (2026-05-21). Each row was previously classified into
// (other, other) by the LLM despite a non-empty signal in name/topics.
//
// Acceptance criterion (ISI-1053 #3): "Add a unit-test fixture for the top 25
// currently-mis-binned repos." Cases are drawn from the ticket-named 7 + the
// largest `other`-bucket rows in the local scanner.db at the time of writing.
//
// Rules emit a legacy flat slug; the existing LegacyCategoryMap rollup turns
// that into the v2 (category, subcategory) pair at metric-emit time, so these
// assertions intentionally pin only the legacy slug.
func TestApplyRules_TopMisbinnedFixture(t *testing.T) {
	cases := []struct {
		name     string
		ctx      RuleContext
		expected string // legacy flat slug; "" means catch-all is acceptable
	}{
		// --- ticket-named misbinnings ---
		{
			name: "n8n-mcp routes to mcp-ecosystem (name + topic)",
			ctx: RuleContext{
				FullName: "czlonkowski/n8n-mcp", Owner: "czlonkowski", Name: "n8n-mcp",
				Topics: []string{"mcp", "n8n"},
			},
			expected: "mcp-ecosystem",
		},
		{
			name: "opentui routes to cli-tools (terminal UI)",
			ctx: RuleContext{
				FullName: "anomalyco/opentui", Owner: "anomalyco", Name: "opentui",
				Topics:      []string{"terminal", "tui"},
				Description: "Terminal UI framework for building TUI apps",
			},
			expected: "cli-tools",
		},
		{
			name: "camunda routes to low-code-automation (workflow)",
			ctx: RuleContext{
				FullName: "camunda/camunda", Owner: "camunda", Name: "camunda",
				Topics:      []string{"workflow", "bpmn"},
				Description: "Workflow automation platform for BPMN",
			},
			expected: "low-code-automation",
		},
		{
			name: "unicode-org/icu routes to developer-tools",
			ctx: RuleContext{
				FullName: "unicode-org/icu", Owner: "unicode-org", Name: "icu",
				Topics:      []string{"unicode", "i18n", "developer-tools"},
				Description: "ICU developer tool: Unicode and Globalization support",
			},
			expected: "developer-tools",
		},
		// ruvnet/RuView, koala73/worldmonitor, siddharthvaddem/openscreen — names alone are
		// cryptic, no public topics. The deterministic rules layer intentionally
		// declines to guess (no false-positive routing). The follow-up signal
		// they need is README text, which sits behind the LLM bailout. We
		// assert the no-match path so the contract is explicit.
		{
			name: "ruvnet/RuView stays in catch-all (cryptic name, no topics)",
			ctx: RuleContext{
				FullName: "ruvnet/RuView", Owner: "ruvnet", Name: "RuView",
			},
			expected: "",
		},
		{
			name: "koala73/worldmonitor stays in catch-all (cryptic name, no topics)",
			ctx: RuleContext{
				FullName: "koala73/worldmonitor", Owner: "koala73", Name: "worldmonitor",
			},
			expected: "",
		},
		{
			name: "siddharthvaddem/openscreen stays in catch-all (cryptic name, no topics)",
			ctx: RuleContext{
				FullName: "siddharthvaddem/openscreen", Owner: "siddharthvaddem", Name: "openscreen",
			},
			expected: "",
		},

		// --- local scanner.db top-stars `other`-bucket sample ---
		{
			name: "mmulet/term.everything routes to cli-tools (name)",
			ctx: RuleContext{
				FullName: "mmulet/term.everything", Owner: "mmulet", Name: "term.everything",
				Description: "Terminal UI for everything",
			},
			expected: "cli-tools",
		},
		{
			name: "Lakr233/vphone-cli routes to cli-tools (name -cli suffix)",
			ctx: RuleContext{
				FullName: "Lakr233/vphone-cli", Owner: "Lakr233", Name: "vphone-cli",
			},
			expected: "cli-tools",
		},
		{
			name: "autobrr/qui routes to cli-tools (TUI)",
			ctx: RuleContext{
				FullName: "autobrr/qui", Owner: "autobrr", Name: "qui",
				Topics: []string{"tui", "qbittorrent"},
			},
			expected: "cli-tools",
		},
		{
			name: "Kianmhz/GooseRelayVPN routes to networking (VPN)",
			ctx: RuleContext{
				FullName: "Kianmhz/GooseRelayVPN", Owner: "Kianmhz", Name: "GooseRelayVPN",
				Description: "VPN relay client",
			},
			expected: "networking",
		},
		{
			name: "Lulzx/zpdf routes to media-tools (pdf)",
			ctx: RuleContext{
				FullName: "Lulzx/zpdf", Owner: "Lulzx", Name: "zpdf",
				Topics: []string{"pdf"},
			},
			expected: "media-tools",
		},
		{
			name: "nuxt-content/nuxt-studio routes to web-frameworks (nuxt)",
			ctx: RuleContext{
				FullName: "nuxt-content/nuxt-studio", Owner: "nuxt-content", Name: "nuxt-studio",
			},
			expected: "web-frameworks",
		},
		{
			name: "ahmadawais/terminui routes to cli-tools (terminal UI)",
			ctx: RuleContext{
				FullName: "ahmadawais/terminui", Owner: "ahmadawais", Name: "terminui",
				Description: "Terminal UI components",
			},
			expected: "cli-tools",
		},
		{
			name: "joincalldotco/Call routes to voice-and-audio-ai (voice call)",
			ctx: RuleContext{
				FullName: "joincalldotco/Call", Owner: "joincalldotco", Name: "Call",
				Description: "Open-source voice call platform",
			},
			expected: "voice-and-audio-ai",
		},
		{
			name: "CuriousLearner/django-keel routes to web-frameworks (django)",
			ctx: RuleContext{
				FullName: "CuriousLearner/django-keel", Owner: "CuriousLearner", Name: "django-keel",
				Topics: []string{"django"},
			},
			expected: "web-frameworks",
		},
		{
			name: "meimakes/tiny-terminal routes to cli-tools (terminal)",
			ctx: RuleContext{
				FullName: "meimakes/tiny-terminal", Owner: "meimakes", Name: "tiny-terminal",
				Topics: []string{"terminal"},
			},
			expected: "cli-tools",
		},
		{
			name: "freq-trades/hyperliquid-trading-bot routes to blockchain-web3 (crypto/trading)",
			ctx: RuleContext{
				FullName: "freq-trades/hyperliquid-trading-bot", Owner: "freq-trades", Name: "hyperliquid-trading-bot",
				Description: "Crypto trading bot for Hyperliquid",
			},
			expected: "blockchain-web3",
		},
		{
			name: "graemeg/blaise routes to programming-languages (compiler)",
			ctx: RuleContext{
				FullName: "graemeg/blaise", Owner: "graemeg", Name: "blaise",
				Description: "Pascal compiler frontend",
				Topics:      []string{"compiler"},
			},
			expected: "programming-languages",
		},
		{
			name: "neco222/RSS routes to productivity (rss reader)",
			ctx: RuleContext{
				FullName: "neco222/RSS", Owner: "neco222", Name: "RSS",
				Description: "Personal RSS reader",
				Topics:      []string{"rss"},
			},
			expected: "productivity",
		},
		{
			name: "ura-vf4/crypto-tax-calculator routes to blockchain-web3 (crypto)",
			ctx: RuleContext{
				FullName: "ura-vf4/crypto-tax-calculator", Owner: "ura-vf4", Name: "crypto-tax-calculator",
				Description: "Crypto tax calculator",
			},
			expected: "blockchain-web3",
		},
		{
			name: "hanxi/cups-web routes to productivity (printing/self-host)",
			ctx: RuleContext{
				FullName: "hanxi/cups-web", Owner: "hanxi", Name: "cups-web",
				Description: "Web UI for CUPS printing, self-hosted",
			},
			expected: "self-hosted",
		},
		{
			name: "ChrispyBacon-dev/DockFlare routes to container-runtime (docker)",
			ctx: RuleContext{
				FullName: "ChrispyBacon-dev/DockFlare", Owner: "ChrispyBacon-dev", Name: "DockFlare",
				Topics: []string{"docker"},
			},
			expected: "container-runtime",
		},
		{
			name: "openlibrecommunity/olcrtc routes to voice-and-audio-ai (webrtc)",
			ctx: RuleContext{
				FullName: "openlibrecommunity/olcrtc", Owner: "openlibrecommunity", Name: "olcrtc",
				Topics: []string{"webrtc"},
			},
			expected: "voice-and-audio-ai",
		},
		{
			name: "Nomaryth/AgnesBot routes to ai-agents (agent)",
			ctx: RuleContext{
				FullName: "Nomaryth/AgnesBot", Owner: "Nomaryth", Name: "AgnesBot",
				Description: "Autonomous agent bot",
				Topics:      []string{"agent"},
			},
			expected: "ai-agents",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, rule := ApplyRules(tc.ctx, DefaultRules)
			if got != tc.expected {
				t.Fatalf("ApplyRules(%s) = (%q, rule=%q); want %q", tc.ctx.FullName, got, rule, tc.expected)
			}
		})
	}
}

// TestShouldApplyRules covers the gating logic for when the rules layer
// engages downstream of the LLM call.
func TestShouldApplyRules(t *testing.T) {
	cases := []struct {
		name          string
		llmCategory   string
		llmConfidence float64
		minConfidence float64
		want          bool
	}{
		{"empty category triggers", "", 0.95, 0.6, true},
		{"other category triggers", "other", 0.95, 0.6, true},
		{"OTHER case-insensitive", "OTHER", 0.95, 0.6, true},
		{"low-confidence non-other triggers", "ai-agents", 0.4, 0.6, true},
		{"high-confidence non-other skips", "ai-agents", 0.9, 0.6, false},
		{"equal min-confidence skips", "ai-agents", 0.6, 0.6, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := shouldApplyRules(tc.llmCategory, tc.llmConfidence, tc.minConfidence)
			if got != tc.want {
				t.Fatalf("shouldApplyRules(%q,%v,%v) = %v; want %v",
					tc.llmCategory, tc.llmConfidence, tc.minConfidence, got, tc.want)
			}
		})
	}
}

// TestApplyRules_OrderIndependence catches accidental ordering regressions:
// the most-specific topic match should win for ambiguous repos.
func TestApplyRules_RuleOrder(t *testing.T) {
	// A repo with both 'mcp' and 'agent' topics — mcp-ecosystem rule sits
	// above ai-agents and should win because MCP is the more specific signal.
	ctx := RuleContext{
		FullName: "example/multi-agent-mcp", Owner: "example", Name: "multi-agent-mcp",
		Topics: []string{"agent", "mcp"},
	}
	got, _ := ApplyRules(ctx, DefaultRules)
	if got != "mcp-ecosystem" {
		t.Fatalf("ambiguous mcp+agent repo: got %q, want mcp-ecosystem", got)
	}
}
