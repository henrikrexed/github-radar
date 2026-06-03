package database

import "fmt"

// TaxonomyProposal is a single ISI-1133 second-pass proposal: a new domain slug
// suggested for a repo that the first pass dropped into the top-level `other`
// sink with high confidence.
type TaxonomyProposal struct {
	ID           int64
	RepoID       int64
	FullName     string
	ProposedSlug string
	Rationale    string
	Confidence   float64
	Model        string
	CreatedAt    string
	UpdatedAt    string
}

// ProposalAggregate is one row of the proposals review queue: a proposed slug
// rolled up across all repos that suggested it, with the repo count and mean
// confidence. Maintainers use this to decide which slugs to promote into
// TaxonomyV2 (internal/database/taxonomy_map.go).
type ProposalAggregate struct {
	ProposedSlug  string
	RepoCount     int
	AvgConfidence float64
	SampleRepos   []string
}

// InsertTaxonomyProposal records a new-domain proposal for a repo. It is
// idempotent per (repo_id, model): re-running classification with the same
// model overwrites the prior proposal for that repo rather than stacking
// duplicates, so the aggregated counts stay one-per-repo.
func (d *DB) InsertTaxonomyProposal(repoID int64, fullName, proposedSlug, rationale string, confidence float64, model string) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	_, err := d.db.Exec(`
		INSERT INTO taxonomy_proposals (repo_id, full_name, proposed_slug, rationale, confidence, model, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, datetime('now'), datetime('now'))
		ON CONFLICT(repo_id, model) DO UPDATE SET
			full_name = excluded.full_name,
			proposed_slug = excluded.proposed_slug,
			rationale = excluded.rationale,
			confidence = excluded.confidence,
			updated_at = datetime('now')`,
		repoID, fullName, proposedSlug, rationale, confidence, model)
	if err != nil {
		return fmt.Errorf("inserting taxonomy proposal for %s: %w", fullName, err)
	}
	return nil
}

// TopTaxonomyProposals returns proposed slugs aggregated by frequency, most
// proposed first, capped at limit (<= 0 means no cap). Each row carries the
// repo count, the mean confidence, and up to a few sample repo names for
// context. This is the review queue that feeds TaxonomyV2 growth.
func (d *DB) TopTaxonomyProposals(limit int) ([]ProposalAggregate, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()

	query := `
		SELECT proposed_slug, COUNT(*) AS repo_count, AVG(confidence) AS avg_conf
		FROM taxonomy_proposals
		GROUP BY proposed_slug
		ORDER BY repo_count DESC, avg_conf DESC, proposed_slug ASC`
	if limit > 0 {
		query += fmt.Sprintf("\n\t\tLIMIT %d", limit)
	}

	rows, err := d.db.Query(query)
	if err != nil {
		return nil, fmt.Errorf("querying top taxonomy proposals: %w", err)
	}
	defer rows.Close()

	var out []ProposalAggregate
	for rows.Next() {
		var agg ProposalAggregate
		if err := rows.Scan(&agg.ProposedSlug, &agg.RepoCount, &agg.AvgConfidence); err != nil {
			return nil, fmt.Errorf("scanning proposal aggregate: %w", err)
		}
		out = append(out, agg)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Attach up to 3 sample repo names per slug for reviewer context.
	for i := range out {
		samples, err := d.proposalSampleRepos(out[i].ProposedSlug, 3)
		if err != nil {
			return nil, err
		}
		out[i].SampleRepos = samples
	}
	return out, nil
}

// proposalSampleRepos returns up to limit repo names that proposed the slug,
// highest confidence first. Caller already holds the read lock.
func (d *DB) proposalSampleRepos(slug string, limit int) ([]string, error) {
	rows, err := d.db.Query(`
		SELECT full_name FROM taxonomy_proposals
		WHERE proposed_slug = ?
		ORDER BY confidence DESC, full_name ASC
		LIMIT ?`, slug, limit)
	if err != nil {
		return nil, fmt.Errorf("querying sample repos for %s: %w", slug, err)
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

// TaxonomyProposalCount returns the total number of persisted proposals (one
// per repo+model). Used by the CLI to print an empty-state message.
func (d *DB) TaxonomyProposalCount() (int, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()

	var n int
	if err := d.db.QueryRow(`SELECT COUNT(*) FROM taxonomy_proposals`).Scan(&n); err != nil {
		return 0, fmt.Errorf("counting taxonomy proposals: %w", err)
	}
	return n, nil
}
