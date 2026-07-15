package main

import (
	"context"
	"errors"
	"fmt"
	"sort"
)

type VerifySnapshotPlaylistsConfig struct {
	SnapshotManifest string
	DeleteResult     string
}

func RunVerifySnapshotPlaylists(ctx context.Context, cfg VerifySnapshotPlaylistsConfig) error {
	paths, err := resolveSnapshotPaths("", cfg.SnapshotManifest)
	if err != nil {
		return err
	}
	deleted := make(map[string]bool)
	if cfg.DeleteResult != "" {
		var result DeleteSnapshottedBatchResult
		if err := readJSONFile(cfg.DeleteResult, &result); err != nil {
			return err
		}
		if result.SchemaVersion != 1 || len(result.Targets) == 0 {
			return errors.New("削除実行記録が空か未対応です")
		}
		for _, target := range result.Targets {
			if !target.OldDeleted || target.FinalOldCount != 0 || !target.PlaylistsVerified {
				return fmt.Errorf("削除完了を保証できない記録があります: %s (%s)", target.Name, target.PersistentID)
			}
			if deleted[target.PersistentID] {
				return fmt.Errorf("削除実行記録の旧IDが重複しています: %s", target.PersistentID)
			}
			deleted[target.PersistentID] = true
		}
	}
	baselines := make(map[string]LivePlaylistSnapshot)
	targetIDs := make(map[string]bool)
	for _, path := range paths {
		var snapshot TargetRecoverySnapshot
		if err := readJSONFile(path, &snapshot); err != nil {
			return err
		}
		targetIDs[snapshot.Target.PersistentID] = true
		for _, playlist := range snapshot.Live.Memberships {
			if existing, ok := baselines[playlist.PersistentID]; ok {
				if !samePlaylistBaseline(existing, playlist) {
					return fmt.Errorf("snapshot間でプレイリスト基準が一致しません: %s", playlist.Name)
				}
			} else {
				baselines[playlist.PersistentID] = playlist
			}
		}
	}
	ids := make([]string, 0, len(baselines))
	for id := range baselines {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	current, err := inspectSpecificPlaylists(ctx, ids)
	if err != nil {
		return err
	}
	byID := make(map[string]playlistInspection, len(current))
	for _, item := range current {
		byID[item.PersistentID] = item
	}
	differences := 0
	for _, id := range ids {
		before := baselines[id]
		after, ok := byID[id]
		if !ok || after.Count != 1 {
			differences++
			fmt.Printf("DIFF %s PID=%s playlist_count=%d\n", before.Name, id, after.Count)
			continue
		}
		if after.Name != before.Name || after.ParentPersistentID != before.ParentPersistentID || after.Smart || normalizeClass(after.SpecialKind) != "none" {
			differences++
			fmt.Printf("DIFF %s PID=%s attributes_changed current_name=%q parent=%s smart=%t special=%s\n", before.Name, id, after.Name, after.ParentPersistentID, after.Smart, after.SpecialKind)
			continue
		}
		expected := withoutPersistentIDs(before.TrackPersistentIDs, deleted)
		if equalStringSlices(expected, after.TrackPersistentIDs) {
			fmt.Printf("OK   %s PID=%s count=%d sha256=%s\n", before.Name, id, len(after.TrackPersistentIDs), playlistOrderSHA256(after.TrackPersistentIDs))
			continue
		}
		differences++
		missingTargets, missingOthers := countMissingOccurrencesBySet(expected, after.TrackPersistentIDs, targetIDs)
		fmt.Printf("DIFF %s PID=%s expected_count=%d actual_count=%d expected_sha256=%s actual_sha256=%s %s\n",
			before.Name, id, len(expected), len(after.TrackPersistentIDs), playlistOrderSHA256(expected), playlistOrderSHA256(after.TrackPersistentIDs), summarizePlaylistIDDifference(expected, after.TrackPersistentIDs)+fmt.Sprintf(" missing_target_occurrences=%d missing_other_occurrences=%d", missingTargets, missingOthers))
	}
	fmt.Printf("プレイリスト基準検証: total=%d exact=%d different=%d deleted=%d\n", len(ids), len(ids)-differences, differences, len(deleted))
	return nil
}

func countMissingOccurrencesBySet(expected, actual []string, set map[string]bool) (inSet, outsideSet int) {
	actualCounts := make(map[string]int)
	for _, id := range actual {
		actualCounts[id]++
	}
	for _, id := range expected {
		if actualCounts[id] > 0 {
			actualCounts[id]--
			continue
		}
		if set[id] {
			inSet++
		} else {
			outsideSet++
		}
	}
	return inSet, outsideSet
}

func summarizePlaylistIDDifference(expected, actual []string) string {
	first := 0
	limit := len(expected)
	if len(actual) < limit {
		limit = len(actual)
	}
	for first < limit && expected[first] == actual[first] {
		first++
	}
	expectedID, actualID := "<end>", "<end>"
	if first < len(expected) {
		expectedID = expected[first]
	}
	if first < len(actual) {
		actualID = actual[first]
	}
	expectedCounts := make(map[string]int)
	actualCounts := make(map[string]int)
	for _, id := range expected {
		expectedCounts[id]++
	}
	for _, id := range actual {
		actualCounts[id]++
	}
	missing, extra := 0, 0
	for id, count := range expectedCounts {
		if count > actualCounts[id] {
			missing += count - actualCounts[id]
		}
	}
	for id, count := range actualCounts {
		if count > expectedCounts[id] {
			extra += count - expectedCounts[id]
		}
	}
	return fmt.Sprintf("first_mismatch_position=%d expected_id=%s actual_id=%s missing_occurrences=%d unexpected_occurrences=%d", first+1, expectedID, actualID, missing, extra)
}
