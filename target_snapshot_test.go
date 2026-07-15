package main

import (
	"strings"
	"testing"
)

func TestValidateMembershipsMultiplePlaylists(t *testing.T) {
	expected := []PlaylistMembership{
		{PlaylistName: "B", PlaylistPersistentID: "BBBB", Position: 7},
		{PlaylistName: "A", PlaylistPersistentID: "AAAA", Position: 2},
		{PlaylistName: "A", PlaylistPersistentID: "AAAA", Position: 9},
	}
	live := []LivePlaylistSnapshot{
		{Name: "A", PersistentID: "AAAA", SpecialKind: "none", TrackCount: 10, TargetPositions: []int{2, 9}, TrackPersistentIDs: make([]string, 10)},
		{Name: "B", PersistentID: "BBBB", SpecialKind: "none", TrackCount: 8, TargetPositions: []int{7}, TrackPersistentIDs: make([]string, 8)},
	}
	if err := validateMemberships(expected, live); err != nil {
		t.Fatalf("validateMemberships: %v", err)
	}
}

func TestValidateMembershipsDetectsPositionDrift(t *testing.T) {
	expected := []PlaylistMembership{{PlaylistName: "A", PlaylistPersistentID: "AAAA", Position: 2}}
	live := []LivePlaylistSnapshot{{Name: "A", PersistentID: "AAAA", SpecialKind: "none", TrackCount: 3, TargetPositions: []int{3}, TrackPersistentIDs: make([]string, 3)}}
	err := validateMemberships(expected, live)
	if err == nil || !strings.Contains(err.Error(), "所属位置") {
		t.Fatalf("expected position error, got %v", err)
	}
}

func TestPlaylistOrderSHA256DistinguishesBoundariesAndOrder(t *testing.T) {
	values := []string{
		playlistOrderSHA256([]string{"AB", "C"}),
		playlistOrderSHA256([]string{"A", "BC"}),
		playlistOrderSHA256([]string{"C", "AB"}),
	}
	for i := range values {
		for j := i + 1; j < len(values); j++ {
			if values[i] == values[j] {
				t.Fatalf("unexpected collision for test values: %d %d", i, j)
			}
		}
	}
}

func TestRecoveryHoldingPlaylistClassification(t *testing.T) {
	if isRecoveryHoldingPlaylist("東映マンガ祭り") {
		t.Fatal("ordinary playlist classified as holding")
	}
	if !isRecoveryHoldingPlaylist("東映マンガ祭り（復元前・保持 20260714）") {
		t.Fatal("holding playlist not classified")
	}
	if !isRecoveryHoldingPlaylist("itunes_sync 復元確認") {
		t.Fatal("staging playlist not classified")
	}
}
