package classification

import (
	"bytes"
	"strings"
	"text/template"
)

// SystemPromptData holds the data available to the system prompt template.
type SystemPromptData struct {
	Categories string // Comma-separated list of allowed categories.
}

// PromptData holds the data available to the user prompt template.
type PromptData struct {
	RepoName    string
	Description string
	Language    string
	Topics      string
	Stars       int
	StarTrend   string
	Readme      string
}

// BuildSystemPrompt renders the system prompt Go template with the given categories.
// The template receives a SystemPromptData with Categories as a comma-separated string.
func BuildSystemPrompt(systemTemplate string, categories []string) (string, error) {
	tmpl, err := template.New("system").Parse(systemTemplate)
	if err != nil {
		return "", err
	}

	data := SystemPromptData{
		Categories: strings.Join(categories, ", "),
	}

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// BuildUserPrompt renders the user prompt Go template with the given PromptData.
func BuildUserPrompt(userTemplate string, data PromptData) (string, error) {
	tmpl, err := template.New("user").Parse(userTemplate)
	if err != nil {
		return "", err
	}

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// DiscoverySystemPrompt is the ISI-1133 second-pass system prompt. It is used
// only after the first pass lands a high-confidence top-level `other`, meaning
// the repo genuinely matches no existing domain. The model is asked to NAME the
// gap with a single kebab-case slug so the corpus can grow TaxonomyV2 instead of
// silently re-accumulating in the `other` sink. Kept as a code constant (not a
// config template) because it is net-new and has no operator-tunable surface.
const DiscoverySystemPrompt = `You are a software taxonomy expert. A repository has been classified into none of the existing domain categories. Your job is to propose the single best NEW domain label that would describe this repository and others like it.

Rules:
- Return exactly one label as a lowercase kebab-case slug (e.g. "game-engine", "bioinformatics", "home-automation"). No spaces, no slashes, no uppercase.
- The label must name a real software domain, broad enough to group many repos but specific enough to be useful. Do NOT return "other", "misc", "general", or "uncategorized".
- Give a one-line rationale.
- Give a confidence in [0,1] for how well-defined and reusable this new domain is.

Respond ONLY with JSON: {"proposed_slug": "<slug>", "rationale": "<one line>", "confidence": <0..1>}`

// DiscoveryUserPromptTemplate renders the per-repo discovery request. It reuses
// the same PromptData shape as the first-pass user prompt.
const DiscoveryUserPromptTemplate = `Repository: {{.RepoName}}
Language: {{.Language}}
Topics: {{.Topics}}
Description: {{.Description}}
Stars: {{.Stars}} ({{.StarTrend}})

README excerpt:
{{.Readme}}

Propose the single best new domain label for this repository.`

// BuildDiscoveryPrompt renders the second-pass discovery user prompt from the
// fixed template. The system prompt is the DiscoverySystemPrompt constant.
func BuildDiscoveryPrompt(data PromptData) (string, error) {
	tmpl, err := template.New("discovery").Parse(DiscoveryUserPromptTemplate)
	if err != nil {
		return "", err
	}

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return "", err
	}
	return buf.String(), nil
}
