package database

import "testing"

func TestInsertTaxonomyProposal_PersistsAndCounts(t *testing.T) {
	db := mustOpen(t)

	if err := db.InsertTaxonomyProposal(1, "octo/game", "game-engine", "builds a 2d engine", 0.92, "qwen3:32b"); err != nil {
		t.Fatalf("InsertTaxonomyProposal: %v", err)
	}

	n, err := db.TaxonomyProposalCount()
	if err != nil {
		t.Fatalf("TaxonomyProposalCount: %v", err)
	}
	if n != 1 {
		t.Fatalf("count = %d, want 1", n)
	}
}

func TestInsertTaxonomyProposal_IdempotentPerRepoModel(t *testing.T) {
	db := mustOpen(t)

	// Same (repo_id, model) inserted twice → one row, last value wins.
	if err := db.InsertTaxonomyProposal(7, "a/b", "old-slug", "first", 0.5, "qwen3:32b"); err != nil {
		t.Fatalf("first insert: %v", err)
	}
	if err := db.InsertTaxonomyProposal(7, "a/b", "new-slug", "second", 0.95, "qwen3:32b"); err != nil {
		t.Fatalf("second insert: %v", err)
	}

	n, err := db.TaxonomyProposalCount()
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 1 {
		t.Fatalf("count = %d, want 1 (idempotent per repo+model)", n)
	}

	aggs, err := db.TopTaxonomyProposals(0)
	if err != nil {
		t.Fatalf("TopTaxonomyProposals: %v", err)
	}
	if len(aggs) != 1 || aggs[0].ProposedSlug != "new-slug" {
		t.Fatalf("aggregates = %+v, want single new-slug row", aggs)
	}
	if aggs[0].AvgConfidence != 0.95 {
		t.Fatalf("avg confidence = %.2f, want 0.95 (overwrite)", aggs[0].AvgConfidence)
	}
}

func TestInsertTaxonomyProposal_DistinctModelsCoexist(t *testing.T) {
	db := mustOpen(t)

	// Same repo, different model → two rows (re-classification under a new model
	// is a fresh proposal, not an overwrite).
	if err := db.InsertTaxonomyProposal(3, "a/b", "slug-x", "r", 0.9, "qwen3:1.7b"); err != nil {
		t.Fatalf("insert m1: %v", err)
	}
	if err := db.InsertTaxonomyProposal(3, "a/b", "slug-x", "r", 0.9, "qwen3:32b"); err != nil {
		t.Fatalf("insert m2: %v", err)
	}

	n, err := db.TaxonomyProposalCount()
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 2 {
		t.Fatalf("count = %d, want 2 (distinct models)", n)
	}
}

func TestTopTaxonomyProposals_AggregatesAndOrders(t *testing.T) {
	db := mustOpen(t)

	// 3 repos propose game-engine, 1 proposes bioinformatics.
	seed := []struct {
		id   int64
		name string
		slug string
		conf float64
	}{
		{1, "o/g1", "game-engine", 0.9},
		{2, "o/g2", "game-engine", 0.8},
		{3, "o/g3", "game-engine", 0.95},
		{4, "o/bio", "bioinformatics", 0.7},
	}
	for _, s := range seed {
		if err := db.InsertTaxonomyProposal(s.id, s.name, s.slug, "r", s.conf, "qwen3:32b"); err != nil {
			t.Fatalf("seed %s: %v", s.name, err)
		}
	}

	aggs, err := db.TopTaxonomyProposals(0)
	if err != nil {
		t.Fatalf("TopTaxonomyProposals: %v", err)
	}
	if len(aggs) != 2 {
		t.Fatalf("got %d aggregates, want 2", len(aggs))
	}
	// Most-proposed slug first.
	if aggs[0].ProposedSlug != "game-engine" || aggs[0].RepoCount != 3 {
		t.Fatalf("top aggregate = %+v, want game-engine x3", aggs[0])
	}
	if aggs[1].ProposedSlug != "bioinformatics" || aggs[1].RepoCount != 1 {
		t.Fatalf("second aggregate = %+v, want bioinformatics x1", aggs[1])
	}
	// Sample repos populated, capped at 3, highest-confidence first.
	if len(aggs[0].SampleRepos) != 3 || aggs[0].SampleRepos[0] != "o/g3" {
		t.Fatalf("samples = %v, want 3 with o/g3 first", aggs[0].SampleRepos)
	}
}

func TestTopTaxonomyProposals_LimitCaps(t *testing.T) {
	db := mustOpen(t)
	for i := int64(1); i <= 5; i++ {
		slug := "slug-" + string(rune('a'+i))
		if err := db.InsertTaxonomyProposal(i, "o/r", slug, "r", 0.9, "qwen3:32b"); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	aggs, err := db.TopTaxonomyProposals(2)
	if err != nil {
		t.Fatalf("TopTaxonomyProposals: %v", err)
	}
	if len(aggs) != 2 {
		t.Fatalf("got %d aggregates, want 2 (limited)", len(aggs))
	}
}
