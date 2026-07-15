package main

import (
	"strings"
	"testing"
)

func TestReplacePersistentIDs(t *testing.T) {
	got := replacePersistentIDs([]string{"A", "X", "B", "Y", "C"}, map[string]string{"X": "NX", "Y": "NY"})
	want := []string{"A", "NX", "B", "NY", "C"}
	if !equalStringSlices(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestParseRestorePlaylistBatchFlagsRequiresBothRebaseInputs(t *testing.T) {
	_, err := parseRestorePlaylistBatchFlags([]string{
		"--snapshot-manifest", "/tmp/original.json",
		"--stage-batch-result", "/tmp/stage.json",
		"--output", "/tmp/out",
		"--rebase-snapshot-manifest", "/tmp/rebase.json",
	})
	if err == nil || !strings.Contains(err.Error(), "--rebase-snapshot-manifestと--prior-delete-result") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestSameRestorePlaylistBatchPlanIncludesRebaseEvidence(t *testing.T) {
	a := RestorePlaylistBatchPlan{SchemaVersion: 1, PriorDeleteSHA256: "A", ReissuedNonTargets: []PlaylistReissuedID{{OldPersistentID: "OLD", NewPersistentID: "NEW"}}}
	b := a
	if !sameRestorePlaylistBatchPlan(a, b) {
		t.Fatal("same plans were rejected")
	}
	b.PriorDeleteSHA256 = "B"
	if sameRestorePlaylistBatchPlan(a, b) {
		t.Fatal("changed prior-delete evidence was accepted")
	}
}
