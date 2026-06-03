package classification

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/hrexed/github-radar/internal/config"
	"github.com/hrexed/github-radar/internal/database"
	"github.com/hrexed/github-radar/internal/github"
)

// Result holds classification output for one repo.
type Result struct {
	Category   string
	Confidence float64
	Reasoning  string
	ModelUsed  string
	ReadmeHash string
	Duration   time.Duration
	Skipped    bool  // true if README unchanged
	Error      error // non-nil if classification failed
	// Proposal is set (non-nil) only when the ISI-1133 two-pass escalation
	// fired and the second LLM pass returned a usable new-domain slug. The
	// caller persists it via DB.InsertTaxonomyProposal. The first-pass verdict
	// (Category/Confidence) is unchanged — the repo still lands in `other`
	// until a maintainer promotes the proposed slug into TaxonomyV2.
	Proposal *DomainProposal
}

// Summary holds batch classification results.
type Summary struct {
	Total       int
	Classified  int
	NeedsReview int
	Skipped     int
	Failed      int
	// Proposals counts how many ISI-1133 taxonomy-discovery proposals were
	// persisted this batch (high-conf `other` repos that got a new-domain
	// slug from the second LLM pass). Zero when escalation is disabled.
	Proposals int
	Duration  time.Duration
	// Capped is true when this cycle's batch was bounded by
	// ClassificationConfig.MaxPerCycle. The remaining repos stay in
	// needs_reclassify / pending and roll into the next cycle.
	Capped bool
}

// Pipeline orchestrates LLM-based repository classification.
type Pipeline struct {
	db     *database.DB
	gh     *github.Client
	ollama *OllamaClient
	cfg    config.ClassificationConfig
}

// NewPipeline creates a classification pipeline with the given dependencies.
func NewPipeline(db *database.DB, gh *github.Client, ollama *OllamaClient, cfg config.ClassificationConfig) *Pipeline {
	return &Pipeline{
		db:     db,
		gh:     gh,
		ollama: ollama,
		cfg:    cfg,
	}
}

// ClassifySingle classifies a single repository by fetching its README,
// building prompts, calling the LLM, and returning the result.
// It does NOT persist the result to the database — the caller decides whether to save.
//
// Description and topics are live-fetched from the GitHub API here instead of
// read from the database (ISI-744, folded into the v3 taxonomy migration).
// The scanner does not persist those fields because they were empty for 100%
// of repos in production; the GitHub API is the authoritative source and
// classification runs are rare enough that one extra `GET /repos/{owner}/{name}`
// per repo is acceptable.
func (p *Pipeline) ClassifySingle(ctx context.Context, repo database.RepoRecord) (*Result, error) {
	start := time.Now()

	// Fetch README via GitHub API.
	owner, name := splitFullName(repo.FullName)
	readmeResp, err := p.gh.GetReadme(ctx, owner, name, "")
	if err != nil {
		return &Result{
			ModelUsed: p.ollama.Model(),
			Duration:  time.Since(start),
			Error:     fmt.Errorf("fetching readme: %w", err),
		}, nil
	}

	var readmeContent string
	if readmeResp.Found {
		readmeContent = readmeResp.Content
	}

	readmeHash := HashReadme(readmeContent)

	// Skip if README hash is unchanged and repo already classified.
	if repo.ReadmeHash != "" && repo.ReadmeHash == readmeHash && repo.PrimaryCategory != "" {
		return &Result{
			Category:   repo.PrimaryCategory,
			Confidence: repo.CategoryConfidence,
			ModelUsed:  repo.ModelUsed,
			ReadmeHash: readmeHash,
			Duration:   time.Since(start),
			Skipped:    true,
		}, nil
	}

	// Live-fetch description + topics from the GitHub API. If the fetch fails
	// we continue with empty values rather than aborting — the README is still
	// the main classifier signal, and matches prior behavior where DB columns
	// were effectively empty strings.
	var description, topics string
	if repoMeta, metaErr := p.gh.GetRepository(ctx, owner, name); metaErr == nil && repoMeta != nil {
		description = repoMeta.Description
		topics = strings.Join(repoMeta.Topics, ",")
	} else if metaErr != nil {
		log.Printf("[classification] WARNING: live-fetch description/topics failed for %s: %v", repo.FullName, metaErr)
	}

	truncated := TruncateReadme(readmeContent, p.cfg.MaxReadmeChars)

	// Build prompts.
	systemPrompt, err := BuildSystemPrompt(p.cfg.SystemPrompt, p.cfg.Categories)
	if err != nil {
		return nil, fmt.Errorf("building system prompt: %w", err)
	}

	starTrend := "stable"
	if repo.Stars > repo.StarsPrev {
		starTrend = "rising"
	} else if repo.Stars < repo.StarsPrev {
		starTrend = "declining"
	}

	userPrompt, err := BuildUserPrompt(p.cfg.UserPrompt, PromptData{
		RepoName:    repo.FullName,
		Description: description,
		Language:    repo.Language,
		Topics:      topics,
		Stars:       repo.Stars,
		StarTrend:   starTrend,
		Readme:      truncated,
	})
	if err != nil {
		return nil, fmt.Errorf("building user prompt: %w", err)
	}

	// Call Ollama LLM.
	llmResult, err := p.ollama.Classify(ctx, systemPrompt, userPrompt)
	if err != nil {
		return &Result{
			ModelUsed:  p.ollama.Model(),
			ReadmeHash: readmeHash,
			Duration:   time.Since(start),
			Error:      fmt.Errorf("ollama classify: %w", err),
		}, nil
	}

	category := llmResult.Category
	confidence := llmResult.Confidence
	reasoning := llmResult.Reasoning

	// ISI-1053 — deterministic rules fallback when the LLM bails to "other"
	// (or returns empty / low-confidence). The rules emit a legacy flat slug
	// that LegacyCategoryMap rolls up to the v2 (category, subcategory) pair,
	// so we stay inside the closed taxonomy. Rule-driven verdicts come back
	// at MinConfidence (= needs_review threshold), so a human reviewer still
	// gets a chance to override a noisy match.
	if shouldApplyRules(category, confidence, p.cfg.MinConfidence) {
		ruleCtx := RuleContext{
			FullName:    repo.FullName,
			Owner:       owner,
			Name:        name,
			Description: description,
			Topics:      splitTopics(topics),
			Language:    repo.Language,
			Readme:      truncated,
		}
		if ruleCat, ruleName := ApplyRules(ruleCtx, DefaultRules); ruleCat != "" {
			category = ruleCat
			confidence = p.cfg.MinConfidence
			reasoning = "rule:" + ruleName + " (llm-fallback from " + llmResult.Category + ")"
		}
	}

	// ISI-1133 — two-pass `other` escalation. When the FINAL verdict (after the
	// rules fallback) is still a high-confidence top-level `other`, the repo
	// genuinely matches no existing domain. Fire a second LLM pass that proposes
	// the best NEW domain slug so the corpus can grow TaxonomyV2 instead of
	// silently re-accumulating in the sink. Behind a config gate (default off);
	// discovery failures are non-fatal and never change the first-pass verdict.
	var proposal *DomainProposal
	if shouldEscalateOther(p.cfg.OtherEscalationEnabled, category, confidence, p.cfg.OtherEscalationMinConfidence) {
		discoveryUser, dErr := BuildDiscoveryPrompt(PromptData{
			RepoName:    repo.FullName,
			Description: description,
			Language:    repo.Language,
			Topics:      topics,
			Stars:       repo.Stars,
			StarTrend:   starTrend,
			Readme:      truncated,
		})
		if dErr != nil {
			log.Printf("[classification] WARNING: building discovery prompt for %s: %v", repo.FullName, dErr)
		} else if prop, pErr := p.ollama.ProposeNewDomain(ctx, DiscoverySystemPrompt, discoveryUser); pErr != nil {
			log.Printf("[classification] WARNING: discovery pass failed for %s: %v", repo.FullName, pErr)
		} else if prop != nil {
			proposal = prop
			log.Printf("[classification] %s → other escalation proposed new domain %q (conf %.2f)", repo.FullName, prop.ProposedSlug, prop.Confidence)
		}
	}

	return &Result{
		Category:   category,
		Confidence: confidence,
		Reasoning:  reasoning,
		ModelUsed:  p.ollama.Model(),
		ReadmeHash: readmeHash,
		Duration:   time.Since(start),
		Proposal:   proposal,
	}, nil
}

// shouldEscalateOther reports whether the ISI-1133 second-pass taxonomy-discovery
// prompt should fire for a first-pass verdict. It triggers only when the config
// gate is on, the final category is the literal top-level `other` sink, and the
// confidence clears the escalation floor. Low-confidence `other` is a
// needs_review refusal, not a genuine taxonomy gap, so it is skipped. Pure +
// side-effect-free so the trigger gate is unit-testable without an LLM.
func shouldEscalateOther(enabled bool, category string, confidence, minConfidence float64) bool {
	if !enabled {
		return false
	}
	if !strings.EqualFold(category, "other") {
		return false
	}
	return confidence >= minConfidence
}

// splitTopics splits the comma-joined topic string produced upstream back into
// its component tokens so the rules layer can inspect each topic individually.
func splitTopics(joined string) []string {
	if joined == "" {
		return nil
	}
	parts := strings.Split(joined, ",")
	out := parts[:0]
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// CheckReadmeHashes checks all classified repos for README content changes.
// For each repo whose README hash has changed, it marks the repo as needs_reclassify
// via UpdateReadmeHash so it will be picked up by the next classification run.
// Returns the number of repos marked for reclassification.
func (p *Pipeline) CheckReadmeHashes(ctx context.Context) (int, error) {
	repos, err := p.db.ClassifiedRepos()
	if err != nil {
		return 0, fmt.Errorf("querying classified repos: %w", err)
	}

	if len(repos) == 0 {
		return 0, nil
	}

	fmt.Fprintf(os.Stderr, "Checking README hashes for %d classified repos...\n", len(repos))
	changed := 0

	for _, repo := range repos {
		select {
		case <-ctx.Done():
			return changed, ctx.Err()
		default:
		}

		owner, name := splitFullName(repo.FullName)
		readmeResp, err := p.gh.GetReadme(ctx, owner, name, "")
		if err != nil {
			log.Printf("[classification] WARNING: failed to fetch README for %s: %v", repo.FullName, err)
			continue
		}

		var readmeContent string
		if readmeResp.Found {
			readmeContent = readmeResp.Content
		}

		newHash := HashReadme(readmeContent)
		hashChanged, err := p.db.UpdateReadmeHash(repo.FullName, newHash)
		if err != nil {
			log.Printf("[classification] ERROR updating readme hash for %s: %v", repo.FullName, err)
			continue
		}

		if hashChanged {
			log.Printf("[classification] README changed for %s, marked needs_reclassify", repo.FullName)
			changed++
		}
	}

	if changed > 0 {
		fmt.Fprintf(os.Stderr, "Detected %d README changes, repos marked for reclassification.\n", changed)
	}
	return changed, nil
}

// ClassifyAll queries the DB for repos needing classification and classifies each one.
// It first checks all classified repos for README hash changes, marking changed ones
// as needs_reclassify so they are included in this classification run.
// Results are persisted to the database. Progress is written to stderr.
func (p *Pipeline) ClassifyAll(ctx context.Context) (*Summary, error) {
	start := time.Now()

	// Pre-step: detect README changes in already-classified repos.
	if _, err := p.CheckReadmeHashes(ctx); err != nil {
		log.Printf("[classification] WARNING: readme hash check failed: %v", err)
		// Continue with classification even if hash check fails.
	}

	repos, err := p.db.ReposNeedingClassification()
	if err != nil {
		return nil, fmt.Errorf("querying repos needing classification: %w", err)
	}

	// ISI-1055: bound the per-cycle batch so a coordinated reclassify
	// wave fans out across cycles instead of blocking one tick. <= 0
	// means unbounded (legacy/compat path).
	capped := false
	pending := len(repos)
	if p.cfg.MaxPerCycle > 0 && pending > p.cfg.MaxPerCycle {
		repos = repos[:p.cfg.MaxPerCycle]
		capped = true
		fmt.Fprintf(os.Stderr, "[classification] max_per_cycle=%d capping batch (pending=%d, deferred=%d)\n",
			p.cfg.MaxPerCycle, pending, pending-p.cfg.MaxPerCycle)
	}

	summary := &Summary{Total: len(repos), Capped: capped}

	for i, repo := range repos {
		select {
		case <-ctx.Done():
			summary.Duration = time.Since(start)
			return summary, ctx.Err()
		default:
		}

		fmt.Fprintf(os.Stderr, "[%d/%d] Classifying %s ...", i+1, summary.Total, repo.FullName)

		result, err := p.ClassifySingle(ctx, repo)
		if err != nil {
			log.Printf("[classification] ERROR classifying %s: %v", repo.FullName, err)
			summary.Failed++
			continue
		}

		if result.Error != nil {
			log.Printf("[classification] ERROR classifying %s: %v", repo.FullName, result.Error)
			summary.Failed++
			continue
		}

		if result.Skipped {
			fmt.Fprintf(os.Stderr, " skipped - no README change\n")
			summary.Skipped++
			continue
		}

		// Persist result using the hash from ClassifySingle (no double fetch).
		// Pass MinConfidence so the DB layer can set needs_review for low-confidence results.
		if err := p.db.UpdateClassification(
			repo.FullName, result.Category, result.Confidence, result.ReadmeHash, result.ModelUsed, p.cfg.MinConfidence,
		); err != nil {
			log.Printf("[classification] ERROR saving classification for %s: %v", repo.FullName, err)
			summary.Failed++
			continue
		}

		// ISI-1133 — persist a taxonomy-discovery proposal if the escalation
		// pass produced one. Idempotent per (repo, model); a failure here is
		// logged but does not fail the classification of the repo itself.
		if result.Proposal != nil {
			if err := p.db.InsertTaxonomyProposal(
				repo.ID, repo.FullName, result.Proposal.ProposedSlug,
				result.Proposal.Rationale, result.Proposal.Confidence, result.ModelUsed,
			); err != nil {
				log.Printf("[classification] WARNING: saving taxonomy proposal for %s: %v", repo.FullName, err)
			} else {
				summary.Proposals++
			}
		}

		if result.Confidence < p.cfg.MinConfidence {
			fmt.Fprintf(os.Stderr, " %s (%.0f%% < %.0f%% threshold → needs_review) [%s]\n",
				result.Category, result.Confidence*100, p.cfg.MinConfidence*100, result.Duration.Round(time.Millisecond))
			summary.NeedsReview++
		} else {
			fmt.Fprintf(os.Stderr, " %s (%.0f%%) [%s]\n",
				result.Category, result.Confidence*100, result.Duration.Round(time.Millisecond))
			summary.Classified++
		}
	}

	summary.Duration = time.Since(start)
	return summary, nil
}

// splitFullName splits "owner/repo" into owner and repo parts.
func splitFullName(fullName string) (string, string) {
	parts := strings.SplitN(fullName, "/", 2)
	if len(parts) != 2 {
		return fullName, ""
	}
	return parts[0], parts[1]
}
