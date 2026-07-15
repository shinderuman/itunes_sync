package main

import "testing"

func TestWithoutPersistentIDRemovesAllOccurrences(t *testing.T) {
	got := withoutPersistentID([]string{"A", "OLD", "B", "OLD", "C"}, "OLD")
	want := []string{"A", "B", "C"}
	if !equalStringSlices(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestSameLiveTargetSnapshotDetectsOrderChange(t *testing.T) {
	base := LiveTargetSnapshot{
		PersistentID: "OLD", Count: 1, Name: "name", Artist: "artist", Album: "album",
		ClassName: "shared track", CloudStatus: "uploaded",
		Memberships: []LivePlaylistSnapshot{{Name: "P", PersistentID: "P1", SpecialKind: "none", TrackCount: 2, TargetPositions: []int{1}, TrackPersistentIDs: []string{"OLD", "X"}, OrderSHA256: "one", RecoveryManaged: true}},
	}
	changed := base
	changed.Memberships = append([]LivePlaylistSnapshot(nil), base.Memberships...)
	changed.Memberships[0].TrackPersistentIDs = []string{"X", "OLD"}
	if sameLiveTargetSnapshot(base, changed) {
		t.Fatal("order change was not detected")
	}
}

func TestSameLiveTargetSnapshotTreatsNilAndEmptyMembershipsAsEqual(t *testing.T) {
	base := LiveTargetSnapshot{
		PersistentID: "OLD", Count: 1, Name: "name", Artist: "artist", Album: "album",
		ClassName: "shared track", CloudStatus: "uploaded", Memberships: nil,
	}
	current := base
	current.Memberships = []LivePlaylistSnapshot{}
	if !sameLiveTargetSnapshot(base, current) {
		t.Fatal("nil and empty membership lists should be semantically equal")
	}
}
