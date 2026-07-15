package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"
)

type DeleteSnapshottedBatchConfig struct {
	SnapshotJSONs    string
	SnapshotManifest string
	OutputDir        string
	Execute          bool
	Resume           bool
}

type BatchDeleteTargetPlan struct {
	SnapshotJSON   string `json:"snapshot_json"`
	SnapshotSHA256 string `json:"snapshot_sha256"`
	PersistentID   string `json:"persistent_id"`
	Name           string `json:"name"`
	SourcePath     string `json:"source_path"`
	SourceSHA256   string `json:"source_sha256"`
}

type BatchDeletePlaylistPlan struct {
	Name               string `json:"name"`
	PersistentID       string `json:"persistent_id"`
	ParentPersistentID string `json:"parent_persistent_id,omitempty"`
	TrackCount         int    `json:"track_count"`
	OrderSHA256        string `json:"order_sha256"`
	RecoveryManaged    bool   `json:"recovery_managed"`
}

type DeleteSnapshottedBatchPlan struct {
	SchemaVersion      int                       `json:"schema_version"`
	CreatedAt          time.Time                 `json:"created_at"`
	ExecuteRequested   bool                      `json:"execute_requested"`
	DeleteScript       string                    `json:"delete_script"`
	DeleteScriptSHA256 string                    `json:"delete_script_sha256"`
	Targets            []BatchDeleteTargetPlan   `json:"targets"`
	Playlists          []BatchDeletePlaylistPlan `json:"playlists"`
	SafetyChecks       []string                  `json:"safety_checks"`
}

type BatchDeleteTargetResult struct {
	PersistentID      string    `json:"persistent_id"`
	Name              string    `json:"name"`
	DeletedAt         time.Time `json:"deleted_at"`
	OldDeleted        bool      `json:"old_deleted"`
	FinalOldCount     int       `json:"final_old_count"`
	PlaylistsVerified bool      `json:"playlists_verified"`
}

type DeleteSnapshottedBatchResult struct {
	SchemaVersion  int                        `json:"schema_version"`
	StartedAt      time.Time                  `json:"started_at"`
	FinishedAt     time.Time                  `json:"finished_at"`
	Phase          string                     `json:"phase"`
	Error          string                     `json:"error,omitempty"`
	Targets        []BatchDeleteTargetResult  `json:"targets"`
	FinalPlaylists []PostDeletePlaylistResult `json:"final_playlists,omitempty"`
}

type loadedBatchTarget struct {
	Path     string
	Hash     string
	Snapshot TargetRecoverySnapshot
}

func RunDeleteSnapshottedBatch(ctx context.Context, cfg DeleteSnapshottedBatchConfig) (returnErr error) {
	paths, err := resolveSnapshotPaths(cfg.SnapshotJSONs, cfg.SnapshotManifest)
	if err != nil {
		return err
	}
	output, err := canonicalFuturePath(cfg.OutputDir)
	if err != nil {
		return err
	}
	deleteScript, err := canonicalExistingFile(filepath.Join("scripts", "delete_verified_cloud_track.applescript"))
	if err != nil {
		return err
	}
	resultPath := filepath.Join(output, "batch-delete-result.json")
	resumeExisting := cfg.Resume
	_, statErr := os.Stat(resultPath)
	switch {
	case cfg.Resume && os.IsNotExist(statErr):
		return errors.New("再開対象のバッチ削除実行記録がありません")
	case cfg.Resume && statErr != nil:
		return statErr
	case !cfg.Resume && cfg.Execute && statErr == nil:
		return errors.New("バッチ削除実行記録が既に存在します。二重実行を拒否します。再開する場合だけ --resume を指定してください")
	case !cfg.Resume && cfg.Execute && statErr != nil && !os.IsNotExist(statErr):
		return statErr
	}
	// The dry-run has already decoded every source and validated the complete live
	// state.  Execute/resume still re-hash every immutable input and the loop below
	// validates the complete live state immediately before each deletion, so avoid
	// repeating the expensive decode plus an identical pre-loop Music scan here.
	plan, targets, baselines, err := buildBatchDeletePlan(ctx, paths, deleteScript, cfg.Execute, cfg.Execute || resumeExisting)
	if err != nil {
		return err
	}
	planPath := filepath.Join(output, "batch-delete-plan.json")
	if !cfg.Execute && !cfg.Resume {
		if _, err := os.Stat(output); err == nil {
			return fmt.Errorf("出力先が既に存在します。上書きしません: %s", output)
		} else if !os.IsNotExist(err) {
			return err
		}
		if err := os.MkdirAll(output, 0o755); err != nil {
			return err
		}
		if err := writeJSONAtomic(planPath, plan); err != nil {
			return err
		}
		printBatchDeletePlan(plan)
		fmt.Println("ドライラン完了: Music、音源、プレイリストへの変更は0件です。")
		return nil
	}
	var approved DeleteSnapshottedBatchPlan
	if err := readJSONFile(planPath, &approved); err != nil {
		return errors.New("先に同じ引数でドライランを実行してください")
	}
	if !sameBatchDeletePlan(approved, *plan) {
		return errors.New("ドライラン後にスナップショット、音源、スクリプト、対象曲、またはプレイリストが変化しました")
	}
	result := DeleteSnapshottedBatchResult{SchemaVersion: 1, StartedAt: time.Now(), Phase: "started"}
	deleted := make(map[string]bool)
	startIndex := 0
	if resumeExisting {
		if err := readJSONFile(resultPath, &result); err != nil {
			return err
		}
		if err := validateBatchDeleteResume(ctx, *plan, targets, result, deleted); err != nil {
			return err
		}
		startIndex = len(result.Targets)
		if _, err := validateBatchState(ctx, targets, baselines, deleted, nil); err != nil {
			return fmt.Errorf("再開前の全状態照合に失敗しました: %w", err)
		}
		if !cfg.Execute {
			fmt.Printf("再開ドライラン完了: 検証済み=%d 残り=%d。Music、音源、プレイリストへの変更は0件です。\n", startIndex, len(targets)-startIndex)
			return nil
		}
		result.Error = ""
		result.FinishedAt = time.Time{}
		result.Phase = fmt.Sprintf("resuming_after_%d_of_%d", startIndex, len(targets))
		if err := writeJSONAtomic(resultPath, result); err != nil {
			return err
		}
		fmt.Printf("バッチ削除を再開: 検証済み=%d 残り=%d\n", startIndex, len(targets)-startIndex)
	}
	defer func() {
		result.FinishedAt = time.Now()
		if returnErr != nil {
			result.Error = returnErr.Error()
		}
		if err := writeJSONAtomic(resultPath, result); err != nil && returnErr == nil {
			returnErr = err
		}
	}()
	if !resumeExisting {
		if err := writeJSONAtomic(resultPath, result); err != nil {
			return err
		}
	}

	for i := startIndex; i < len(targets); i++ {
		target := targets[i]
		positions, err := validateBatchStateWithRetry(ctx, targets, baselines, deleted, &target, 45*time.Second)
		if err != nil {
			return err
		}
		args := []string{target.Snapshot.Target.PersistentID, target.Snapshot.Target.Name, "uploaded"}
		for _, playlist := range target.Snapshot.Live.Memberships {
			values := positions[playlist.PersistentID]
			if len(values) != 1 {
				return fmt.Errorf("現在の対象位置が1件ではありません: %s %s positions=%v", target.Snapshot.Target.Name, playlist.Name, values)
			}
			args = append(args, playlist.PersistentID, fmt.Sprintf("%d", values[0]))
		}
		fmt.Printf("バッチ削除: %s (%s)\n", target.Snapshot.Target.Name, target.Snapshot.Target.PersistentID)
		cmdArgs := append([]string{deleteScript}, args...)
		cmd := exec.CommandContext(ctx, "osascript", cmdArgs...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("バッチ対象削除に失敗しました: %s: %w: %s", target.Snapshot.Target.Name, err, strings.TrimSpace(stderr.String()))
		}
		entry := BatchDeleteTargetResult{PersistentID: target.Snapshot.Target.PersistentID, Name: target.Snapshot.Target.Name, DeletedAt: time.Now(), OldDeleted: true}
		result.Targets = append(result.Targets, entry)
		if err := writeJSONAtomic(resultPath, result); err != nil {
			return err
		}
		deleted[target.Snapshot.Target.PersistentID] = true
		count, err := waitForTargetAbsent(ctx, target.Snapshot.Target.PersistentID, 30*time.Second)
		result.Targets[len(result.Targets)-1].FinalOldCount = count
		if err != nil {
			return err
		}
		checks, err := validateBatchPlaylistsWithRetry(ctx, baselines, deleted, 45*time.Second)
		if err != nil {
			return err
		}
		result.Targets[len(result.Targets)-1].PlaylistsVerified = true
		result.FinalPlaylists = checks
		result.Phase = fmt.Sprintf("deleted_%d_of_%d", len(result.Targets), len(targets))
		if err := writeJSONAtomic(resultPath, result); err != nil {
			return err
		}
	}
	result.Phase = "all_deleted_and_playlists_verified"
	if err := writeJSONAtomic(resultPath, result); err != nil {
		return err
	}
	fmt.Printf("バッチ削除直後検証成功: %d曲の旧IDが0件\n", len(targets))
	return nil
}

func parseSnapshotPaths(value string) ([]string, error) {
	parts := strings.Split(value, ",")
	if len(parts) < 2 {
		return nil, errors.New("--snapshots は2件以上必要です")
	}
	result := make([]string, 0, len(parts))
	seen := make(map[string]bool)
	for _, part := range parts {
		path, err := canonicalExistingFile(strings.TrimSpace(part))
		if err != nil {
			return nil, err
		}
		if seen[path] {
			return nil, fmt.Errorf("同じスナップショットが重複しています: %s", path)
		}
		seen[path] = true
		result = append(result, path)
	}
	return result, nil
}

func buildBatchDeletePlan(ctx context.Context, paths []string, deleteScript string, execute bool, skipInitialLiveValidation bool) (*DeleteSnapshottedBatchPlan, []loadedBatchTarget, map[string]LivePlaylistSnapshot, error) {
	plan := &DeleteSnapshottedBatchPlan{
		SchemaVersion: 1, CreatedAt: time.Now(), ExecuteRequested: execute, DeleteScript: deleteScript,
		SafetyChecks: []string{
			"全復元元音源のSHA-256一致と全編デコード成功",
			"削除前は全対象曲・全所属・全プレイリスト順序が各スナップショットと一致",
			"1曲ごとに現在順序を基準順序−削除済みID群と比較してから対象だけを削除",
			"各削除直後に旧ID 0件と全プレイリスト順序を再検証",
		},
	}
	var targets []loadedBatchTarget
	baselines := make(map[string]LivePlaylistSnapshot)
	seenTargets := make(map[string]bool)
	for _, path := range paths {
		var snapshot TargetRecoverySnapshot
		if err := readJSONFile(path, &snapshot); err != nil {
			return nil, nil, nil, err
		}
		if snapshot.SchemaVersion != 1 || !snapshot.ReadOnly || !snapshot.SourceDecodeChecked {
			return nil, nil, nil, fmt.Errorf("検証済みスナップショットではありません: %s", path)
		}
		pid := snapshot.Target.PersistentID
		if seenTargets[pid] {
			return nil, nil, nil, fmt.Errorf("対象旧IDが重複しています: %s", pid)
		}
		seenTargets[pid] = true
		hash, err := sha256File(path)
		if err != nil {
			return nil, nil, nil, err
		}
		currentSourceHash, err := sha256File(snapshot.SourcePath)
		if err != nil || currentSourceHash != snapshot.SourceSHA256 {
			return nil, nil, nil, fmt.Errorf("復元元音源がスナップショットから変化しました: %s", snapshot.SourcePath)
		}
		if !skipInitialLiveValidation {
			if err := verifyAudioDecode(ctx, snapshot.SourcePath); err != nil {
				return nil, nil, nil, fmt.Errorf("復元元全編デコード: %s: %w", snapshot.Target.Name, err)
			}
		}
		targets = append(targets, loadedBatchTarget{Path: path, Hash: hash, Snapshot: snapshot})
		plan.Targets = append(plan.Targets, BatchDeleteTargetPlan{SnapshotJSON: path, SnapshotSHA256: hash, PersistentID: pid, Name: snapshot.Target.Name, SourcePath: snapshot.SourcePath, SourceSHA256: snapshot.SourceSHA256})
		for _, playlist := range snapshot.Live.Memberships {
			if existing, ok := baselines[playlist.PersistentID]; ok {
				if !samePlaylistBaseline(existing, playlist) {
					return nil, nil, nil, fmt.Errorf("共有プレイリストの基準スナップショットが一致しません: %s", playlist.Name)
				}
				continue
			}
			baselines[playlist.PersistentID] = playlist
		}
	}
	if len(targets) < 2 {
		return nil, nil, nil, errors.New("バッチ対象は2曲以上必要です")
	}
	scriptHash, err := sha256File(deleteScript)
	if err != nil {
		return nil, nil, nil, err
	}
	plan.DeleteScriptSHA256 = scriptHash
	playlistIDs := make([]string, 0, len(baselines))
	for id := range baselines {
		playlistIDs = append(playlistIDs, id)
	}
	sort.Strings(playlistIDs)
	for _, id := range playlistIDs {
		p := baselines[id]
		plan.Playlists = append(plan.Playlists, BatchDeletePlaylistPlan{Name: p.Name, PersistentID: id, ParentPersistentID: p.ParentPersistentID, TrackCount: p.TrackCount, OrderSHA256: p.OrderSHA256, RecoveryManaged: p.RecoveryManaged})
	}
	if !skipInitialLiveValidation {
		if _, err := validateBatchStateWithRetry(ctx, targets, baselines, map[string]bool{}, nil, 45*time.Second); err != nil {
			return nil, nil, nil, err
		}
	}
	return plan, targets, baselines, nil
}

func validateBatchDeleteResume(ctx context.Context, plan DeleteSnapshottedBatchPlan, targets []loadedBatchTarget, result DeleteSnapshottedBatchResult, deleted map[string]bool) error {
	if result.SchemaVersion != 1 || len(result.Targets) == 0 {
		return errors.New("再開対象の削除実行記録が空か未対応です")
	}
	if result.Phase == "all_deleted_and_playlists_verified" || len(result.Targets) >= len(targets) {
		return errors.New("バッチ削除は既に完了しているため再開しません")
	}
	for i, entry := range result.Targets {
		if i >= len(plan.Targets) || entry.PersistentID != plan.Targets[i].PersistentID || entry.Name != plan.Targets[i].Name {
			return fmt.Errorf("削除実行記録が承認済み計画の先頭部分と一致しません: index=%d", i+1)
		}
		if !entry.OldDeleted || entry.FinalOldCount != 0 || !entry.PlaylistsVerified {
			return fmt.Errorf("削除完了を保証できない実行記録があります: %s (%s)", entry.Name, entry.PersistentID)
		}
		if deleted[entry.PersistentID] {
			return fmt.Errorf("削除実行記録の旧IDが重複しています: %s", entry.PersistentID)
		}
		live, err := inspectTargetAndPlaylists(ctx, entry.PersistentID)
		if err != nil {
			return err
		}
		if live.Count != 0 {
			return fmt.Errorf("削除済み旧IDがMusicに再出現しています: %s count=%d", entry.PersistentID, live.Count)
		}
		deleted[entry.PersistentID] = true
	}
	return nil
}

func validateBatchStateWithRetry(ctx context.Context, targets []loadedBatchTarget, baselines map[string]LivePlaylistSnapshot, deleted map[string]bool, current *loadedBatchTarget, timeout time.Duration) (map[string][]int, error) {
	deadline := time.Now().Add(timeout)
	var lastErr error
	announced := false
	for {
		positions, err := validateBatchState(ctx, targets, baselines, deleted, current)
		if err == nil {
			return positions, nil
		}
		lastErr = err
		if !announced {
			fmt.Printf("Musicの一時差分を検出。最大%s、変更せず再照合します: %v\n", timeout, err)
			announced = true
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("再照合しても状態が安定しません: %w", lastErr)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

func validateBatchPlaylistsWithRetry(ctx context.Context, baselines map[string]LivePlaylistSnapshot, deleted map[string]bool, timeout time.Duration) ([]PostDeletePlaylistResult, error) {
	deadline := time.Now().Add(timeout)
	var lastErr error
	announced := false
	for {
		checks, err := validateBatchPlaylists(ctx, baselines, deleted)
		if err == nil {
			return checks, nil
		}
		lastErr = err
		if !announced {
			fmt.Printf("Musicの一時的なプレイリスト差分を検出。最大%s、変更せず再照合します: %v\n", timeout, err)
			announced = true
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("再照合してもプレイリストが安定しません: %w", lastErr)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

func validateBatchState(ctx context.Context, targets []loadedBatchTarget, baselines map[string]LivePlaylistSnapshot, deleted map[string]bool, current *loadedBatchTarget) (map[string][]int, error) {
	if _, err := validateBatchPlaylists(ctx, baselines, deleted); err != nil {
		return nil, err
	}
	positions := make(map[string][]int)
	if current != nil {
		live, err := inspectTargetAndPlaylists(ctx, current.Snapshot.Target.PersistentID)
		if err != nil {
			return nil, err
		}
		if err := validateLiveTarget(current.Snapshot.Target, live); err != nil {
			return nil, err
		}
		for _, membership := range live.Memberships {
			baseline, ok := baselines[membership.PersistentID]
			if !ok || !containsPersistentID(baseline.TrackPersistentIDs, current.Snapshot.Target.PersistentID) {
				return nil, fmt.Errorf("計画外のプレイリスト所属があります: %s", membership.Name)
			}
			positions[membership.PersistentID] = membership.TargetPositions
		}
		if len(positions) != len(current.Snapshot.Live.Memberships) {
			return nil, errors.New("現在の通常プレイリスト所属数がスナップショットと一致しません")
		}
		return positions, nil
	}
	for _, target := range targets {
		if deleted[target.Snapshot.Target.PersistentID] {
			continue
		}
		live, err := inspectTargetAndPlaylists(ctx, target.Snapshot.Target.PersistentID)
		if err != nil {
			return nil, err
		}
		if err := validateLiveTarget(target.Snapshot.Target, live); err != nil {
			return nil, err
		}
		normalizeLiveMemberships(&live)
		if !sameLiveTargetSnapshot(target.Snapshot.Live, live) {
			return nil, fmt.Errorf("対象曲または全所属順序がスナップショットから変化しました: %s", target.Snapshot.Target.Name)
		}
	}
	return positions, nil
}

func validateBatchPlaylists(ctx context.Context, baselines map[string]LivePlaylistSnapshot, deleted map[string]bool) ([]PostDeletePlaylistResult, error) {
	ids := make([]string, 0, len(baselines))
	for id := range baselines {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	inspected, err := inspectSpecificPlaylists(ctx, ids)
	if err != nil {
		return nil, err
	}
	if len(inspected) != len(ids) {
		return nil, errors.New("バッチ基準プレイリストの読取件数が一致しません")
	}
	byID := make(map[string]playlistInspection, len(inspected))
	for _, item := range inspected {
		byID[item.PersistentID] = item
	}
	var checks []PostDeletePlaylistResult
	for _, id := range ids {
		before := baselines[id]
		after, ok := byID[id]
		if !ok || after.Count != 1 || after.Name != before.Name || after.ParentPersistentID != before.ParentPersistentID || after.Smart || normalizeClass(after.SpecialKind) != "none" {
			return nil, fmt.Errorf("バッチ基準プレイリスト属性が変化しました: %s", before.Name)
		}
		expected := withoutPersistentIDs(before.TrackPersistentIDs, deleted)
		check := PostDeletePlaylistResult{Name: before.Name, PersistentID: id, ExpectedCount: len(expected), ActualCount: len(after.TrackPersistentIDs), ExpectedSHA256: playlistOrderSHA256(expected), ActualSHA256: playlistOrderSHA256(after.TrackPersistentIDs), ExactOrderMatch: equalStringSlices(expected, after.TrackPersistentIDs)}
		checks = append(checks, check)
		if !check.ExactOrderMatch {
			return nil, fmt.Errorf("バッチ基準から想定外のプレイリスト変更があります: %s", before.Name)
		}
	}
	return checks, nil
}

func withoutPersistentIDs(ids []string, removed map[string]bool) []string {
	result := make([]string, 0, len(ids))
	for _, id := range ids {
		if !removed[id] {
			result = append(result, id)
		}
	}
	return result
}

func samePlaylistBaseline(a, b LivePlaylistSnapshot) bool {
	a.TargetPositions = nil
	b.TargetPositions = nil
	return reflect.DeepEqual(a, b)
}

func sameBatchDeletePlan(a, b DeleteSnapshottedBatchPlan) bool {
	return a.SchemaVersion == b.SchemaVersion && a.DeleteScript == b.DeleteScript && a.DeleteScriptSHA256 == b.DeleteScriptSHA256 && reflect.DeepEqual(a.Targets, b.Targets) && reflect.DeepEqual(a.Playlists, b.Playlists)
}

func printBatchDeletePlan(plan *DeleteSnapshottedBatchPlan) {
	fmt.Println("=== スナップショット済みバッチ削除計画 ===")
	for i, target := range plan.Targets {
		fmt.Printf("%d. %s (%s) SHA-256=%s\n", i+1, target.Name, target.PersistentID, target.SourceSHA256)
	}
	for _, playlist := range plan.Playlists {
		role := "正式"
		if !playlist.RecoveryManaged {
			role = "Codex保全用"
		}
		fmt.Printf("基準: %s [%s] 曲数=%d 順序SHA-256=%s\n", playlist.Name, role, playlist.TrackCount, playlist.OrderSHA256)
	}
}
