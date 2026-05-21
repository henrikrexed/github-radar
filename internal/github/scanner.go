package github

import (
	"context"
	"fmt"
	"time"

	"github.com/hrexed/github-radar/internal/scoring"
	"github.com/hrexed/github-radar/internal/state"
)

// Scanner orchestrates repository data collection with state persistence.
type Scanner struct {
	client          *Client
	collector       *Collector
	store           *state.Store
	calculator      *scoring.Calculator
	onLog           func(level, msg string, args ...interface{})
	onBatchFallback func(result string)
}

// NewScanner creates a new scanner with the given client and state store.
func NewScanner(client *Client, store *state.Store) *Scanner {
	collector := NewCollector(client)

	return &Scanner{
		client:     client,
		collector:  collector,
		store:      store,
		calculator: scoring.NewCalculatorWithDefaults(),
	}
}

// SetScoringWeights sets custom scoring weights. Preserves any
// ClampNegatives setting previously applied via SetClampNegatives.
func (s *Scanner) SetScoringWeights(weights scoring.Weights) {
	prev := true
	if s.calculator != nil {
		prev = s.calculator.ClampNegatives()
	}
	s.calculator = scoring.NewCalculator(weights)
	s.calculator.SetClampNegatives(prev)
}

// SetClampNegatives toggles the scoring.clamp_negatives flag on the
// underlying calculator. ISI-1026 Option B — kept as a setter so
// SIGHUP-driven config reload can apply changes without reconstructing
// the scanner.
func (s *Scanner) SetClampNegatives(clamp bool) {
	if s.calculator == nil {
		s.calculator = scoring.NewCalculatorWithDefaults()
	}
	s.calculator.SetClampNegatives(clamp)
}

// SetLogger sets a logging callback.
func (s *Scanner) SetLogger(fn func(level, msg string, args ...interface{})) {
	s.onLog = fn
}

func (s *Scanner) SetBatchFallbackCallback(fn func(result string)) {
	s.onBatchFallback = fn
}

func (s *Scanner) log(level, msg string, args ...interface{}) {
	if s.onLog != nil {
		s.onLog(level, msg, args...)
	}
}

// ScanResult contains the result of a scan operation.
type ScanResult struct {
	StartTime   time.Time
	EndTime     time.Time
	Total       int
	Successful  int
	Failed      int
	Skipped     int
	Updated     int
	RepoGone    int
	FailedRepos []string
	GoneRepos   []string
}

// Repo represents a repository to scan.
type Repo struct {
	Owner string
	Name  string
}

// Scan collects data for the given repositories and updates state.
func (s *Scanner) Scan(ctx context.Context, repos []Repo) (*ScanResult, error) {
	result := &ScanResult{
		StartTime: time.Now(),
	}

	s.log("info", "Starting scan", "repo_count", len(repos))

	for _, repo := range repos {
		select {
		case <-ctx.Done():
			s.log("warn", "Scan cancelled", "completed", result.Successful+result.Failed)
			result.EndTime = time.Now()
			return result, ctx.Err()
		default:
		}

		result.Total++

		// Get previous state for conditional requests and velocity calculation
		prevState := s.store.GetRepoState(fmt.Sprintf("%s/%s", repo.Owner, repo.Name))
		var cond *ConditionalInfo
		if prevState != nil {
			cond = &ConditionalInfo{
				ETag:         prevState.ETag,
				LastModified: prevState.LastModified,
			}
		}

		// Collect data
		collResult := s.collector.CollectRepoConditional(ctx, repo.Owner, repo.Name, cond)

		if collResult.Error != nil {
			if IsRepoNotFoundError(collResult.Error) {
				result.RepoGone++
				result.GoneRepos = append(result.GoneRepos, collResult.FullName)
				s.log("info", "Repo not found (deleted/renamed), classified as repo_gone", "repo", collResult.FullName)
			} else {
				result.Failed++
				result.FailedRepos = append(result.FailedRepos, collResult.FullName)
				s.log("warn", "Failed to collect repo", "repo", collResult.FullName, "error", collResult.Error)
			}
			continue
		}

		if collResult.Skipped {
			result.Skipped++
			s.log("debug", "Repo unchanged (304)", "repo", collResult.FullName)
			continue
		}

		result.Successful++

		// Update state with new data
		s.updateRepoState(repo.Owner, repo.Name, &collResult, prevState)
		result.Updated++
	}

	// Save state
	s.store.SetLastScan(time.Now())
	if err := s.store.Save(); err != nil {
		s.log("error", "Failed to save state", "error", err)
		// Continue even if save fails - we have the results
	}

	result.EndTime = time.Now()
	s.log("info", "Scan complete",
		"total", result.Total,
		"successful", result.Successful,
		"failed", result.Failed,
		"repo_gone", result.RepoGone,
		"skipped", result.Skipped,
		"duration", result.EndTime.Sub(result.StartTime))

	return result, nil
}

// updateRepoState updates the state store with collection results.
func (s *Scanner) updateRepoState(owner, name string, result *CollectionResult, prev *state.RepoState) {
	fullName := fmt.Sprintf("%s/%s", owner, name)

	newState := state.RepoState{
		Owner:         owner,
		Name:          name,
		LastCollected: result.Collected,
	}

	// Store conditional request info for future requests
	if result.ConditionInfo != nil {
		newState.ETag = result.ConditionInfo.ETag
		newState.LastModified = result.ConditionInfo.LastModified
	}

	if result.Metrics != nil {
		newState.Stars = result.Metrics.Stars
		newState.Forks = result.Metrics.Forks
	}

	if result.Activity != nil {
		newState.Contributors = result.Activity.Contributors
		newState.MergedPRs7d = result.Activity.MergedPRs7d
		newState.NewIssues7d = result.Activity.NewIssues7d
	}

	// Carry forward release history, then append new release if we observe one.
	if prev != nil {
		newState.LatestReleaseAt = prev.LatestReleaseAt
		if len(prev.RecentReleaseDates) > 0 {
			newState.RecentReleaseDates = append(newState.RecentReleaseDates, prev.RecentReleaseDates...)
		}
	}
	if result.Activity != nil && result.Activity.LatestRelease != nil {
		latest := result.Activity.LatestRelease.PublishedAt
		if !latest.IsZero() && !latest.Equal(newState.LatestReleaseAt) {
			// Prepend newest, keep max 10
			newState.RecentReleaseDates = append([]time.Time{latest}, newState.RecentReleaseDates...)
			if len(newState.RecentReleaseDates) > 10 {
				newState.RecentReleaseDates = newState.RecentReleaseDates[:10]
			}
			newState.LatestReleaseAt = latest
		}
	}

	// Build scoring metrics from current and previous data
	metrics := scoring.RepoMetrics{
		Stars:              newState.Stars,
		Forks:              newState.Forks,
		Contributors:       newState.Contributors,
		MergedPRs7d:        newState.MergedPRs7d,
		NewIssues7d:        newState.NewIssues7d,
		RecentReleaseDates: newState.RecentReleaseDates,
		Now:                result.Collected,
	}

	// Include previous state for velocity calculations
	if prev != nil && !prev.LastCollected.IsZero() {
		metrics.StarsPrev = prev.Stars
		metrics.ForksPrev = prev.Forks
		metrics.ContributorsPrev = prev.Contributors
		metrics.DaysElapsed = result.Collected.Sub(prev.LastCollected).Hours() / 24
		metrics.PrevStarVelocity = prev.StarVelocity

		// Store previous values for reference
		newState.StarsPrev = prev.Stars
		newState.ForksPrev = prev.Forks
		newState.ContributorsPrev = prev.Contributors
	}

	// Calculate all velocities using the scoring calculator
	velocities := s.calculator.CalculateVelocities(metrics)
	newState.StarVelocity = velocities.StarVelocity
	newState.StarAcceleration = velocities.StarAcceleration
	newState.ForkVelocity = velocities.ForkVelocity
	newState.ReleaseCadence = velocities.ReleaseCadence
	newState.PRVelocity = velocities.PRVelocity
	newState.IssueVelocity = velocities.IssueVelocity
	newState.ContributorGrowth = velocities.ContributorGrowth

	// Calculate raw growth score
	newState.GrowthScore = s.calculator.CalculateRawScore(velocities)

	s.store.SetRepoState(fullName, newState)
}

// NormalizeAllScores normalizes growth scores across all tracked repos.
// This should be called after a scan to update normalized scores.
func (s *Scanner) NormalizeAllScores() {
	allStates := s.store.AllRepoStates()
	if len(allStates) == 0 {
		return
	}

	// Convert to scored repos for normalization
	repos := make([]scoring.ScoredRepo, 0, len(allStates))
	for fullName, repoState := range allStates {
		repos = append(repos, scoring.ScoredRepo{
			FullName: fullName,
			RawScore: repoState.GrowthScore,
		})
	}

	// Normalize scores
	normalized := scoring.NormalizeScores(repos)

	// Update state with normalized scores
	for _, scored := range normalized {
		if repoState := s.store.GetRepoState(scored.FullName); repoState != nil {
			repoState.NormalizedGrowthScore = scored.NormalizedScore
			s.store.SetRepoState(scored.FullName, *repoState)
		}
	}
}

// GetTopRepos returns the top N repos by normalized growth score.
func (s *Scanner) GetTopRepos(n int) []scoring.ScoredRepo {
	allStates := s.store.AllRepoStates()
	if len(allStates) == 0 {
		return nil
	}

	repos := make([]scoring.ScoredRepo, 0, len(allStates))
	for fullName, repoState := range allStates {
		repos = append(repos, scoring.ScoredRepo{
			FullName: fullName,
			Velocities: scoring.VelocityMetrics{
				StarVelocity:      repoState.StarVelocity,
				StarAcceleration:  repoState.StarAcceleration,
				PRVelocity:        repoState.PRVelocity,
				IssueVelocity:     repoState.IssueVelocity,
				ContributorGrowth: repoState.ContributorGrowth,
			},
			RawScore:        repoState.GrowthScore,
			NormalizedScore: repoState.NormalizedGrowthScore,
		})
	}

	return scoring.TopN(repos, n)
}

// ScanBulk performs a refresh sweep using the GraphQL bulk metadata
// fetch (one HTTP call per 50 repos) and skips repos returning NotFound.
// Activity metrics (7d PRs/issues, releases, contributors) are still
// collected via REST per-repo but only when `collectActivity` is set.
//
// This path is used for the hot + warm tiers from the refresh classifier
// where throughput matters more than per-repo 304 caching; the cold
// tier continues to use `Scan()` which pairs REST with conditional GET.
func (s *Scanner) ScanBulk(ctx context.Context, repos []Repo) (*ScanResult, error) {
	result := &ScanResult{StartTime: time.Now()}
	result.Total = len(repos)

	if len(repos) == 0 {
		result.EndTime = time.Now()
		return result, nil
	}

	s.log("info", "Starting bulk scan via GraphQL", "repo_count", len(repos))

	bulk, err := s.client.BulkFetchMetadata(ctx, repos)
	if err != nil {
		s.log("warn", "Bulk fetch failed", "error", err, "partial_metrics", len(bulk.Metrics))
		// Fall through — caller may still want the partial results.
	}
	if n := len(bulk.FailedBatches); n > 0 {
		s.log("warn", "Bulk fetch had per-batch failures",
			"failed_batches", n,
			"partial_metrics", len(bulk.Metrics),
			"first_error", bulk.FailedBatches[0].Err)

		fbSuccess, fbFail := s.client.RetryFailedBatches(ctx, repos, bulk)
		s.log("info", "Batch fallback retry complete",
			"fallback_success", fbSuccess,
			"fallback_fail", fbFail)
		if s.onBatchFallback != nil {
			if fbSuccess > 0 {
				for i := 0; i < fbSuccess; i++ {
					s.onBatchFallback("success")
				}
			}
			if fbFail > 0 {
				for i := 0; i < fbFail; i++ {
					s.onBatchFallback("fail")
				}
			}
		}
	}

	notFound := make(map[string]struct{}, len(bulk.NotFound))
	for _, fn := range bulk.NotFound {
		notFound[fn] = struct{}{}
	}

	for _, repo := range repos {
		select {
		case <-ctx.Done():
			s.log("warn", "Bulk scan cancelled", "completed", result.Successful+result.Failed)
			result.EndTime = time.Now()
			return result, ctx.Err()
		default:
		}

		fullName := fmt.Sprintf("%s/%s", repo.Owner, repo.Name)

		if _, gone := notFound[fullName]; gone {
			result.RepoGone++
			result.GoneRepos = append(result.GoneRepos, fullName)
			s.log("info", "Repo not found via graphql (deleted/renamed), classified as repo_gone", "repo", fullName)
			continue
		}

		metrics := bulk.Metrics[fullName]
		if metrics == nil {
			result.Failed++
			result.FailedRepos = append(result.FailedRepos, fullName)
			continue
		}

		prevState := s.store.GetRepoState(fullName)
		collResult := &CollectionResult{
			Owner:     repo.Owner,
			Name:      repo.Name,
			FullName:  fullName,
			Metrics:   metrics,
			Collected: time.Now(),
		}

		// Activity collection (T5b — ISI-765): the GraphQL bulk fetch
		// now folds in 7-day PR/issue counts, mentionable-user count
		// (contributor proxy) and latest-release info, so the
		// per-repo REST fan-out (4 sub-calls) is avoided on hot/warm/
		// new tiers. Fall back to the REST path only when the
		// GraphQL activity is absent or was truncated by the 100-node
		// page cap (very-high-velocity repos like kubernetes/...).
		if s.collector != nil && s.collector.collectActivity {
			if metrics.Activity != nil && !metrics.ActivityTruncated {
				collResult.Activity = metrics.Activity
			} else if activity, err := s.client.GetActivityMetrics(ctx, repo.Owner, repo.Name); err == nil {
				collResult.Activity = activity
			}
		}

		s.updateRepoState(repo.Owner, repo.Name, collResult, prevState)
		result.Successful++
		result.Updated++
	}

	s.store.SetLastScan(time.Now())
	if err := s.store.Save(); err != nil {
		s.log("error", "Failed to save state", "error", err)
	}

	result.EndTime = time.Now()
	s.log("info", "Bulk scan complete",
		"total", result.Total,
		"successful", result.Successful,
		"failed", result.Failed,
		"repo_gone", result.RepoGone,
		"duration", result.EndTime.Sub(result.StartTime))
	return result, nil
}

// GetClient returns the underlying GitHub client.
func (s *Scanner) GetClient() *Client {
	return s.client
}

// GetStore returns the state store.
func (s *Scanner) GetStore() *state.Store {
	return s.store
}
