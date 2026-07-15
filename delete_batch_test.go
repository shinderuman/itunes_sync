package main

import "testing"

func TestWithoutPersistentIDs(t *testing.T) {
	got := withoutPersistentIDs([]string{"A", "X", "B", "Y", "X", "C"}, map[string]bool{"X": true, "Y": true})
	want := []string{"A", "B", "C"}
	if !equalStringSlices(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestSamePlaylistBaselineIgnoresOnlyTargetPositions(t *testing.T) {
	a := LivePlaylistSnapshot{Name: "P", PersistentID: "PID", SpecialKind: "none", TrackCount: 2, TrackPersistentIDs: []string{"A", "B"}, TargetPositions: []int{1}, OrderSHA256: "hash", RecoveryManaged: true}
	b := a
	b.TargetPositions = []int{2}
	if !samePlaylistBaseline(a, b) {
		t.Fatal("target-specific positions should not make shared baseline differ")
	}
	b.TrackPersistentIDs = []string{"B", "A"}
	if samePlaylistBaseline(a, b) {
		t.Fatal("order change must make baseline differ")
	}
}
