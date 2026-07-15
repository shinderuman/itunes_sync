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

type RestorePlaylistBatchConfig struct {
	SnapshotJSONs          string
	SnapshotManifest       string
	RebaseSnapshotManifest string
	PriorDeleteResult      string
	StageRunDirs           string
	StageBatchResult       string
	OutputDir              string
	Label                  string
	AllowCloudPending      bool
	Execute                bool
	Resume                 bool
}

type PlaylistReissuedID struct {
	OldPersistentID string `json:"old_persistent_id"`
	NewPersistentID string `json:"new_persistent_id"`
}

type PlaylistBatchInsertion struct {
	Position        int    `json:"position"`
	OldPersistentID string `json:"old_persistent_id"`
	NewPersistentID string `json:"new_persistent_id"`
}

type PlaylistBatchMapping struct {
	OldPersistentID    string `json:"old_persistent_id"`
	NewPersistentID    string `json:"new_persistent_id"`
	StageRunDir        string `json:"stage_run_dir"`
	StagePlanSHA256    string `json:"stage_plan_sha256"`
	StageResultSHA256  string `json:"stage_result_sha256"`
	AudioSHA256        string `json:"audio_sha256"`
	EncodedAudioSHA256 string `json:"encoded_audio_sha256"`
	NewLocation        string `json:"new_location"`
	NewCloudStatus     string `json:"new_cloud_status"`
}

type PlaylistBatchPlanItem struct {
	Name               string                   `json:"name"`
	SourcePersistentID string                   `json:"source_persistent_id"`
	ParentPersistentID string                   `json:"parent_persistent_id,omitempty"`
	SourceCount        int                      `json:"source_count"`
	SourceOrderSHA256  string                   `json:"source_order_sha256"`
	OriginalCount      int                      `json:"original_count"`
	DesiredOrderSHA256 string                   `json:"desired_order_sha256"`
	Insertions         []PlaylistBatchInsertion `json:"insertions"`
	ShadowName         string                   `json:"shadow_name"`
	BackupName         string                   `json:"backup_name"`
}

type RestorePlaylistBatchPlan struct {
	SchemaVersion       int                     `json:"schema_version"`
	CreatedAt           time.Time               `json:"created_at"`
	ExecuteRequested    bool                    `json:"execute_requested"`
	CloudPendingAllowed bool                    `json:"cloud_pending_allowed"`
	SnapshotFiles       []BatchDeleteTargetPlan `json:"snapshot_files"`
	RebaseSnapshotFiles []BatchDeleteTargetPlan `json:"rebase_snapshot_files,omitempty"`
	PriorDeleteResult   string                  `json:"prior_delete_result,omitempty"`
	PriorDeleteSHA256   string                  `json:"prior_delete_sha256,omitempty"`
	ReissuedNonTargets  []PlaylistReissuedID    `json:"reissued_non_targets,omitempty"`
	Mappings            []PlaylistBatchMapping  `json:"mappings"`
	RebuildScript       string                  `json:"rebuild_script"`
	RebuildScriptSHA256 string                  `json:"rebuild_script_sha256"`
	PromoteScript       string                  `json:"promote_script"`
	PromoteScriptSHA256 string                  `json:"promote_script_sha256"`
	Playlists           []PlaylistBatchPlanItem `json:"playlists"`
	SafetyChecks        []string                `json:"safety_checks"`
}

type RestorePlaylistBatchResult struct {
	SchemaVersion int                    `json:"schema_version"`
	StartedAt     time.Time              `json:"started_at"`
	FinishedAt    time.Time              `json:"finished_at"`
	Phase         string                 `json:"phase"`
	Error         string                 `json:"error,omitempty"`
	Playlists     []PlaylistShadowResult `json:"playlists"`
}

func RunRestorePlaylistBatch(ctx context.Context, cfg RestorePlaylistBatchConfig) (returnErr error) {
	snapshotPaths, err := resolveSnapshotPaths(cfg.SnapshotJSONs, cfg.SnapshotManifest)
	if err != nil {
		return err
	}
	stageRuns, err := resolveStageRunDirs(cfg.StageRunDirs, cfg.StageBatchResult)
	if err != nil {
		return err
	}
	var rebaseSnapshotPaths []string
	priorDeleteResult := ""
	if strings.TrimSpace(cfg.RebaseSnapshotManifest) != "" {
		rebaseSnapshotPaths, err = resolveSnapshotPaths("", cfg.RebaseSnapshotManifest)
		if err != nil {
			return err
		}
		priorDeleteResult, err = canonicalExistingFile(cfg.PriorDeleteResult)
		if err != nil {
			return err
		}
	}
	output, err := canonicalFuturePath(cfg.OutputDir)
	if err != nil {
		return err
	}
	rebuildScript, err := canonicalExistingFile(filepath.Join("scripts", "rebuild_playlist_shadow_batch.applescript"))
	if err != nil {
		return err
	}
	promoteScript, err := canonicalExistingFile(filepath.Join("scripts", "promote_playlist_shadow_batch.applescript"))
	if err != nil {
		return err
	}
	plan, baselines, desiredByPlaylist, err := buildRestorePlaylistBatchPlan(ctx, snapshotPaths, rebaseSnapshotPaths, priorDeleteResult, stageRuns, rebuildScript, promoteScript, cfg.Label, cfg.AllowCloudPending, cfg.Execute)
	if err != nil {
		return err
	}
	planPath := filepath.Join(output, "playlist-batch-plan.json")
	if !cfg.Execute {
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
		printRestorePlaylistBatchPlan(plan)
		fmt.Println("ドライラン完了: Music、音源、プレイリストへの変更は0件です。")
		return nil
	}
	var approved RestorePlaylistBatchPlan
	if err := readJSONFile(planPath, &approved); err != nil {
		return errors.New("先に同じ引数でドライランを実行してください")
	}
	if !sameRestorePlaylistBatchPlan(approved, *plan) {
		return errors.New("ドライラン後に対象曲、音源、スクリプト、または正式プレイリストが変化しました")
	}
	resultPath := filepath.Join(output, "playlist-batch-result.json")
	result := RestorePlaylistBatchResult{SchemaVersion: 1, StartedAt: time.Now(), Phase: "started"}
	if cfg.Resume {
		if err := readJSONFile(resultPath, &result); err != nil {
			return fmt.Errorf("再開対象のバッチ影復元実行記録: %w", err)
		}
		if err := validatePlaylistBatchResume(ctx, *plan, desiredByPlaylist, result); err != nil {
			return err
		}
		result.Error = ""
		result.FinishedAt = time.Time{}
		result.Phase = "all_shadows_verified"
	} else if _, err := os.Stat(resultPath); err == nil {
		return errors.New("バッチ影復元実行記録が既に存在します。二重実行を拒否します。検証済み影から再開する場合だけ --resume を指定してください")
	} else if !os.IsNotExist(err) {
		return err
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
	if err := writeJSONAtomic(resultPath, result); err != nil {
		return err
	}

	if !cfg.Resume {
		for _, playlistPlan := range plan.Playlists {
			shadowPID, err := rebuildPlaylistBatchShadow(ctx, rebuildScript, playlistPlan)
			if err != nil {
				return err
			}
			inspected, err := inspectSpecificPlaylists(ctx, []string{shadowPID})
			if err != nil {
				return err
			}
			if len(inspected) != 1 || inspected[0].Count != 1 {
				return fmt.Errorf("バッチ影プレイリストを一意に取得できません: %s", playlistPlan.Name)
			}
			desired := desiredByPlaylist[playlistPlan.SourcePersistentID]
			entry := PlaylistShadowResult{
				Name: playlistPlan.Name, OldSourcePersistentID: playlistPlan.SourcePersistentID, ShadowPersistentID: shadowPID,
				ExpectedCount: len(desired), ActualCount: len(inspected[0].TrackPersistentIDs),
				ExpectedOrderSHA256: playlistPlan.DesiredOrderSHA256, ActualOrderSHA256: playlistOrderSHA256(inspected[0].TrackPersistentIDs),
				ExactOrderVerified: equalStringSlices(desired, inspected[0].TrackPersistentIDs),
			}
			result.Playlists = append(result.Playlists, entry)
			if !entry.ExactOrderVerified {
				return fmt.Errorf("バッチ影プレイリストの全順序が一致しません。正式名へ昇格しません: %s", playlistPlan.Name)
			}
		}
		result.Phase = "all_shadows_verified"
		if err := writeJSONAtomic(resultPath, result); err != nil {
			return err
		}
	}
	removed := make(map[string]bool)
	if len(plan.RebaseSnapshotFiles) != 0 {
		for _, snapshot := range plan.RebaseSnapshotFiles {
			removed[snapshot.PersistentID] = true
		}
	} else {
		for _, mapping := range plan.Mappings {
			removed[mapping.OldPersistentID] = true
		}
	}
	if _, err := inspectPlaylistSourcesWithRetry(ctx, plan.Playlists, baselines, removed, 45*time.Second); err != nil {
		return err
	}
	for i, playlistPlan := range plan.Playlists {
		entry := &result.Playlists[i]
		if err := promotePlaylistBatchShadow(ctx, promoteScript, playlistPlan, entry.ShadowPersistentID); err != nil {
			return err
		}
		inspected, err := inspectSpecificPlaylists(ctx, []string{entry.ShadowPersistentID, playlistPlan.SourcePersistentID})
		if err != nil {
			return err
		}
		if len(inspected) != 2 || inspected[0].Count != 1 || inspected[1].Count != 1 || inspected[0].Name != playlistPlan.Name || inspected[1].Name != playlistPlan.BackupName {
			return fmt.Errorf("バッチ昇格後のプレイリスト名・IDが一致しません: %s", playlistPlan.Name)
		}
		desired := desiredByPlaylist[playlistPlan.SourcePersistentID]
		if !equalStringSlices(desired, inspected[0].TrackPersistentIDs) {
			return fmt.Errorf("バッチ昇格後の正式プレイリスト全順序が一致しません: %s", playlistPlan.Name)
		}
		entry.FinalOfficialPersistentID = entry.ShadowPersistentID
		entry.FinalHoldingPersistentID = playlistPlan.SourcePersistentID
		entry.FinalOfficialName = inspected[0].Name
		entry.FinalHoldingName = inspected[1].Name
		entry.ActualCount = len(inspected[0].TrackPersistentIDs)
		entry.ActualOrderSHA256 = playlistOrderSHA256(inspected[0].TrackPersistentIDs)
		entry.ExactOrderVerified = true
		entry.Promoted = true
		if err := writeJSONAtomic(resultPath, result); err != nil {
			return err
		}
	}
	result.Phase = "promoted_and_exact_order_verified"
	if err := writeJSONAtomic(resultPath, result); err != nil {
		return err
	}
	for _, playlist := range result.Playlists {
		fmt.Printf("バッチ正式プレイリスト復元成功: %s PID=%s 曲数=%d 順序SHA-256=%s\n", playlist.Name, playlist.FinalOfficialPersistentID, playlist.ActualCount, playlist.ActualOrderSHA256)
	}
	return nil
}

func validatePlaylistBatchResume(ctx context.Context, plan RestorePlaylistBatchPlan, desiredByPlaylist map[string][]string, result RestorePlaylistBatchResult) error {
	if result.SchemaVersion != 1 || result.Phase != "all_shadows_verified" || len(result.Playlists) != len(plan.Playlists) {
		return fmt.Errorf("再開できる影検証完了記録ではありません: phase=%s result=%d plan=%d", result.Phase, len(result.Playlists), len(plan.Playlists))
	}
	shadowIDs := make([]string, 0, len(result.Playlists))
	for i, entry := range result.Playlists {
		playlistPlan := plan.Playlists[i]
		if entry.Name != playlistPlan.Name || entry.OldSourcePersistentID != playlistPlan.SourcePersistentID || entry.ShadowPersistentID == "" || !entry.ExactOrderVerified || entry.Promoted || entry.FinalOfficialPersistentID != "" || entry.FinalHoldingPersistentID != "" {
			return fmt.Errorf("再開用の影記録が計画または未昇格状態と一致しません: %s", playlistPlan.Name)
		}
		shadowIDs = append(shadowIDs, entry.ShadowPersistentID)
	}
	inspected, err := inspectSpecificPlaylists(ctx, shadowIDs)
	if err != nil {
		return err
	}
	if len(inspected) != len(plan.Playlists) {
		return errors.New("再開時の影プレイリスト読取件数が一致しません")
	}
	for i, playlistPlan := range plan.Playlists {
		current := inspected[i]
		desired := desiredByPlaylist[playlistPlan.SourcePersistentID]
		if current.Count != 1 || current.PersistentID != shadowIDs[i] || current.Name != playlistPlan.ShadowName || current.ParentPersistentID != playlistPlan.ParentPersistentID || current.Smart || normalizeClass(current.SpecialKind) != "none" || !equalStringSlices(current.TrackPersistentIDs, desired) {
			return fmt.Errorf("再開時に影プレイリストの属性または全順序が変化しています: %s", playlistPlan.Name)
		}
	}
	return nil
}

func inspectPlaylistSourcesWithRetry(ctx context.Context, plans []PlaylistBatchPlanItem, baselines map[string]LivePlaylistSnapshot, removed map[string]bool, timeout time.Duration) ([]playlistInspection, error) {
	ids := make([]string, 0, len(plans))
	for _, plan := range plans {
		ids = append(ids, plan.SourcePersistentID)
	}
	deadline := time.Now().Add(timeout)
	var lastErr error
	for {
		inspected, err := inspectSpecificPlaylists(ctx, ids)
		if err == nil && len(inspected) == len(plans) {
			valid := true
			for i, playlistPlan := range plans {
				current := inspected[i]
				baseline, ok := baselines[playlistPlan.SourcePersistentID]
				expectedCurrent := withoutPersistentIDs(baseline.TrackPersistentIDs, removed)
				if !ok || current.Count != 1 || current.PersistentID != playlistPlan.SourcePersistentID || current.Name != playlistPlan.Name || current.ParentPersistentID != playlistPlan.ParentPersistentID || current.Smart || normalizeClass(current.SpecialKind) != "none" || len(current.TrackPersistentIDs) != playlistPlan.SourceCount || playlistOrderSHA256(current.TrackPersistentIDs) != playlistPlan.SourceOrderSHA256 || !equalStringSlices(expectedCurrent, current.TrackPersistentIDs) {
					lastErr = fmt.Errorf("影検証後に正式プレイリストが変化しました。改名しません: %s", playlistPlan.Name)
					valid = false
					break
				}
			}
			if valid {
				return inspected, nil
			}
		} else if err != nil {
			lastErr = err
		} else {
			lastErr = errors.New("昇格直前の正式プレイリスト読取件数が一致しません")
		}
		if time.Now().After(deadline) {
			return nil, lastErr
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

func buildRestorePlaylistBatchPlan(ctx context.Context, snapshotPaths, rebaseSnapshotPaths []string, priorDeleteResult string, stageRuns []string, rebuildScript, promoteScript, label string, allowCloudPending, execute bool) (*RestorePlaylistBatchPlan, map[string]LivePlaylistSnapshot, map[string][]string, error) {
	if len(snapshotPaths) != len(stageRuns) {
		return nil, nil, nil, fmt.Errorf("snapshot=%d と stage-run=%d の件数が一致しません", len(snapshotPaths), len(stageRuns))
	}
	plan := &RestorePlaylistBatchPlan{
		SchemaVersion: 1, CreatedAt: time.Now(), ExecuteRequested: execute, CloudPendingAllowed: allowCloudPending, RebuildScript: rebuildScript, PromoteScript: promoteScript,
		SafetyChecks: []string{
			"全旧IDは0件、全新IDはfile trackで救出元と音声パケットSHA-256一致・stage全編デコード済み",
			"正式プレイリストは削除前基準から全旧IDだけを除いた全順序と一致",
			"すべての影プレイリストを全ID順序検証するまで正式名を変更しない",
			"昇格後も正式名・親・曲数・全ID順序を再検証する",
		},
	}
	var snapshots []loadedBatchTarget
	baselines := make(map[string]LivePlaylistSnapshot)
	for _, path := range snapshotPaths {
		var snapshot TargetRecoverySnapshot
		if err := readJSONFile(path, &snapshot); err != nil {
			return nil, nil, nil, err
		}
		hash, err := sha256File(path)
		if err != nil {
			return nil, nil, nil, err
		}
		snapshots = append(snapshots, loadedBatchTarget{Path: path, Hash: hash, Snapshot: snapshot})
		plan.SnapshotFiles = append(plan.SnapshotFiles, BatchDeleteTargetPlan{SnapshotJSON: path, SnapshotSHA256: hash, PersistentID: snapshot.Target.PersistentID, Name: snapshot.Target.Name, SourcePath: snapshot.SourcePath, SourceSHA256: snapshot.SourceSHA256})
		for _, playlist := range snapshot.Live.Memberships {
			if existing, ok := baselines[playlist.PersistentID]; ok {
				if !samePlaylistBaseline(existing, playlist) {
					return nil, nil, nil, fmt.Errorf("共有プレイリスト基準が一致しません: %s", playlist.Name)
				}
			} else {
				baselines[playlist.PersistentID] = playlist
			}
		}
	}
	stageByOld := make(map[string]PlaylistBatchMapping)
	for _, runDir := range stageRuns {
		var stagePlan StageRestorePlan
		planPath := filepath.Join(runDir, "restore-plan.json")
		if err := readJSONFile(planPath, &stagePlan); err != nil {
			return nil, nil, nil, err
		}
		var stageResult StageRestoreResult
		resultPath := filepath.Join(runDir, "restore-result.json")
		if err := readJSONFile(resultPath, &stageResult); err != nil {
			return nil, nil, nil, err
		}
		if stagePlan.OldTrack == nil || !stagePlan.ExpectOldRemoved || stageResult.Phase != "verified" || !stageResult.NewDecodeChecked || stageResult.OldTrackStillPresent {
			return nil, nil, nil, fmt.Errorf("検証済みstage-runではありません: %s", runDir)
		}
		oldPID := stagePlan.OldTrack.PersistentID
		if _, exists := stageByOld[oldPID]; exists {
			return nil, nil, nil, fmt.Errorf("同じ旧IDのstage-runが重複しています: %s", oldPID)
		}
		pair, err := inspectTrackPair(ctx, oldPID, stageResult.NewPersistentID)
		if err != nil {
			return nil, nil, nil, err
		}
		status := strings.ToLower(strings.TrimSpace(pair.New.CloudStatus))
		cloudReady := status == "uploaded" || status == "matched"
		cloudPending := allowCloudPending && (status == "" || status == "unknown")
		if pair.Old.Count != 0 || pair.New.Count != 1 || normalizeClass(pair.New.ClassName) != "filetrack" || (!cloudReady && !cloudPending) {
			return nil, nil, nil, fmt.Errorf("stage曲のクラウド同期が未完了です: old=%s new=%s status=%s", oldPID, stageResult.NewPersistentID, pair.New.CloudStatus)
		}
		location, err := canonicalExistingFile(pair.New.Location)
		if err != nil {
			return nil, nil, nil, err
		}
		sourceHash, err := sha256File(stagePlan.SourcePath)
		if err != nil || sourceHash != stagePlan.SourceSHA256 || sourceHash != stageResult.SourceSHA256 {
			return nil, nil, nil, fmt.Errorf("stage救出元SHA-256不一致: %s", oldPID)
		}
		sourceAudioHash, err := encodedAudioHash(ctx, stagePlan.SourcePath)
		if err != nil {
			return nil, nil, nil, err
		}
		locationAudioHash, err := encodedAudioHash(ctx, location)
		if err != nil || locationAudioHash != sourceAudioHash {
			return nil, nil, nil, fmt.Errorf("stage音声パケットSHA-256不一致: %s", oldPID)
		}
		planHash, _ := sha256File(planPath)
		resultHash, _ := sha256File(resultPath)
		mapping := PlaylistBatchMapping{OldPersistentID: oldPID, NewPersistentID: stageResult.NewPersistentID, StageRunDir: runDir, StagePlanSHA256: planHash, StageResultSHA256: resultHash, AudioSHA256: sourceHash, EncodedAudioSHA256: sourceAudioHash, NewLocation: location, NewCloudStatus: status}
		stageByOld[oldPID] = mapping
		plan.Mappings = append(plan.Mappings, mapping)
	}
	for _, snapshot := range snapshots {
		mapping, ok := stageByOld[snapshot.Snapshot.Target.PersistentID]
		if !ok || mapping.AudioSHA256 != snapshot.Snapshot.SourceSHA256 {
			return nil, nil, nil, fmt.Errorf("スナップショットに対応するstage-runがないか音源SHAが不一致です: %s", snapshot.Snapshot.Target.PersistentID)
		}
	}
	sort.Slice(plan.Mappings, func(i, j int) bool { return plan.Mappings[i].OldPersistentID < plan.Mappings[j].OldPersistentID })
	rebuildHash, err := sha256File(rebuildScript)
	if err != nil {
		return nil, nil, nil, err
	}
	plan.RebuildScriptSHA256 = rebuildHash
	promoteHash, err := sha256File(promoteScript)
	if err != nil {
		return nil, nil, nil, err
	}
	plan.PromoteScriptSHA256 = promoteHash

	removed := make(map[string]bool)
	newByOld := make(map[string]string)
	for _, mapping := range plan.Mappings {
		removed[mapping.OldPersistentID] = true
		newByOld[mapping.OldPersistentID] = mapping.NewPersistentID
	}
	currentBaselines := baselines
	desiredByPlaylist := make(map[string][]string)
	insertionsByPlaylist := make(map[string][]PlaylistBatchInsertion)
	if len(rebaseSnapshotPaths) != 0 {
		var err error
		currentBaselines, removed, desiredByPlaylist, insertionsByPlaylist, err = buildRebasedPlaylistEvidence(plan, snapshots, baselines, rebaseSnapshotPaths, priorDeleteResult, newByOld)
		if err != nil {
			return nil, nil, nil, err
		}
		plan.SafetyChecks = append(plan.SafetyChecks,
			"旧251件と再発行後216件は復旧元絶対パス・SHA-256・曲メタデータで一対一対応",
			"対象外の再発行IDは同じ絶対位置での一対一置換だけを許可",
			"現在順序は再発行後基準から216旧IDだけを除いた全順序と一致",
		)
	} else {
		for id, baseline := range baselines {
			desiredByPlaylist[id] = replacePersistentIDs(baseline.TrackPersistentIDs, newByOld)
			for position, oldPID := range baseline.TrackPersistentIDs {
				if newPID, ok := newByOld[oldPID]; ok {
					insertionsByPlaylist[id] = append(insertionsByPlaylist[id], PlaylistBatchInsertion{Position: position + 1, OldPersistentID: oldPID, NewPersistentID: newPID})
				}
			}
		}
	}
	managedIDs := make([]string, 0)
	for id, baseline := range currentBaselines {
		if baseline.RecoveryManaged {
			managedIDs = append(managedIDs, id)
		}
	}
	sort.Strings(managedIDs)
	inspected, err := inspectSpecificPlaylists(ctx, managedIDs)
	if err != nil {
		return nil, nil, nil, err
	}
	byID := make(map[string]playlistInspection, len(inspected))
	for _, item := range inspected {
		byID[item.PersistentID] = item
	}
	for _, id := range managedIDs {
		baseline := currentBaselines[id]
		current, ok := byID[id]
		if !ok || current.Count != 1 || current.Name != baseline.Name || current.ParentPersistentID != baseline.ParentPersistentID || current.Smart || normalizeClass(current.SpecialKind) != "none" {
			return nil, nil, nil, fmt.Errorf("正式プレイリスト属性が基準から変化しました: %s", baseline.Name)
		}
		expectedCurrent := withoutPersistentIDs(baseline.TrackPersistentIDs, removed)
		if !equalStringSlices(expectedCurrent, current.TrackPersistentIDs) {
			return nil, nil, nil, fmt.Errorf("正式プレイリストが全旧IDだけを除いた順序ではありません: %s", baseline.Name)
		}
		desired := desiredByPlaylist[id]
		if len(desired) == 0 {
			return nil, nil, nil, fmt.Errorf("復元後順序がありません: %s", baseline.Name)
		}
		item := PlaylistBatchPlanItem{Name: baseline.Name, SourcePersistentID: id, ParentPersistentID: baseline.ParentPersistentID, SourceCount: len(current.TrackPersistentIDs), SourceOrderSHA256: playlistOrderSHA256(current.TrackPersistentIDs), OriginalCount: len(baseline.TrackPersistentIDs), DesiredOrderSHA256: playlistOrderSHA256(desired), ShadowName: baseline.Name + "（復元検証 " + label + "）", BackupName: baseline.Name + "（復元前・保持 " + label + "）"}
		item.OriginalCount = len(desired)
		item.Insertions = append(item.Insertions, insertionsByPlaylist[id]...)
		if len(item.Insertions) == 0 {
			return nil, nil, nil, fmt.Errorf("正式プレイリストにバッチ対象がありません: %s", baseline.Name)
		}
		plan.Playlists = append(plan.Playlists, item)
	}
	return plan, currentBaselines, desiredByPlaylist, nil
}

func buildRebasedPlaylistEvidence(plan *RestorePlaylistBatchPlan, original []loadedBatchTarget, originalBaselines map[string]LivePlaylistSnapshot, rebasePaths []string, priorDeleteResult string, stageNewByOriginal map[string]string) (map[string]LivePlaylistSnapshot, map[string]bool, map[string][]string, map[string][]PlaylistBatchInsertion, error) {
	originalByIdentity := make(map[string]loadedBatchTarget, len(original))
	originalByPID := make(map[string]loadedBatchTarget, len(original))
	for _, item := range original {
		key := snapshotAudioIdentity(item.Snapshot)
		if _, exists := originalByIdentity[key]; exists {
			return nil, nil, nil, nil, fmt.Errorf("元251件で同じ復旧元絶対パス・SHA-256が重複しています: %s", item.Snapshot.SourcePath)
		}
		originalByIdentity[key] = item
		originalByPID[item.Snapshot.Target.PersistentID] = item
	}

	rebaseBaselines := make(map[string]LivePlaylistSnapshot)
	currentByOriginal := make(map[string]string, len(rebasePaths))
	currentTargetIDs := make(map[string]bool, len(rebasePaths))
	for _, path := range rebasePaths {
		var snapshot TargetRecoverySnapshot
		if err := readJSONFile(path, &snapshot); err != nil {
			return nil, nil, nil, nil, err
		}
		hash, err := sha256File(path)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		originalItem, ok := originalByIdentity[snapshotAudioIdentity(snapshot)]
		if !ok || !sameSnapshotTrackIdentity(originalItem.Snapshot, snapshot) {
			return nil, nil, nil, nil, fmt.Errorf("再発行後snapshotを元251件へ厳密対応できません: %s", path)
		}
		oldPID := originalItem.Snapshot.Target.PersistentID
		if _, exists := currentByOriginal[oldPID]; exists || currentTargetIDs[snapshot.Target.PersistentID] {
			return nil, nil, nil, nil, fmt.Errorf("再発行後target ID対応が重複しています: old=%s current=%s", oldPID, snapshot.Target.PersistentID)
		}
		currentByOriginal[oldPID] = snapshot.Target.PersistentID
		currentTargetIDs[snapshot.Target.PersistentID] = true
		plan.RebaseSnapshotFiles = append(plan.RebaseSnapshotFiles, BatchDeleteTargetPlan{SnapshotJSON: path, SnapshotSHA256: hash, PersistentID: snapshot.Target.PersistentID, Name: snapshot.Target.Name, SourcePath: snapshot.SourcePath, SourceSHA256: snapshot.SourceSHA256})
		for _, playlist := range snapshot.Live.Memberships {
			if existing, exists := rebaseBaselines[playlist.PersistentID]; exists {
				if !samePlaylistBaseline(existing, playlist) {
					return nil, nil, nil, nil, fmt.Errorf("再発行後の共有プレイリスト基準が一致しません: %s", playlist.Name)
				}
			} else {
				rebaseBaselines[playlist.PersistentID] = playlist
			}
		}
	}
	if len(currentByOriginal) != len(rebasePaths) || len(currentByOriginal) >= len(original) {
		return nil, nil, nil, nil, fmt.Errorf("rebase対象件数が不正です: original=%d rebase=%d", len(original), len(currentByOriginal))
	}

	missingPrior := make(map[string]bool)
	for pid := range originalByPID {
		if _, exists := currentByOriginal[pid]; !exists {
			missingPrior[pid] = true
		}
	}
	priorPath, err := canonicalExistingFile(priorDeleteResult)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	priorHash, err := sha256File(priorPath)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	var prior DeleteSnapshottedBatchResult
	if err := readJSONFile(priorPath, &prior); err != nil {
		return nil, nil, nil, nil, err
	}
	if prior.SchemaVersion != 1 || len(prior.Targets) != len(missingPrior) || prior.Phase != fmt.Sprintf("deleted_%d_of_%d", len(prior.Targets), len(original)) {
		return nil, nil, nil, nil, fmt.Errorf("先行削除結果がrebase欠落集合と一致する完了点ではありません: phase=%s targets=%d missing=%d", prior.Phase, len(prior.Targets), len(missingPrior))
	}
	seenPrior := make(map[string]bool, len(prior.Targets))
	for i, target := range prior.Targets {
		if i >= len(original) || target.PersistentID != original[i].Snapshot.Target.PersistentID || !missingPrior[target.PersistentID] || seenPrior[target.PersistentID] || !target.OldDeleted || target.FinalOldCount != 0 || !target.PlaylistsVerified {
			return nil, nil, nil, nil, fmt.Errorf("先行削除記録が元snapshot順序・欠落集合・検証状態と一致しません: index=%d id=%s", i+1, target.PersistentID)
		}
		seenPrior[target.PersistentID] = true
	}
	for pid := range missingPrior {
		if !seenPrior[pid] {
			return nil, nil, nil, nil, fmt.Errorf("先行削除結果に欠落IDがありません: %s", pid)
		}
	}
	plan.PriorDeleteResult = priorPath
	plan.PriorDeleteSHA256 = priorHash

	reissued := make(map[string]string)
	reissuedReverse := make(map[string]string)
	managedIDs := make([]string, 0)
	for id, baseline := range originalBaselines {
		if baseline.RecoveryManaged {
			managedIDs = append(managedIDs, id)
		}
	}
	sort.Strings(managedIDs)
	for _, id := range managedIDs {
		before := originalBaselines[id]
		after, ok := rebaseBaselines[id]
		if !ok || before.Name != after.Name || before.ParentPersistentID != after.ParentPersistentID || before.Smart != after.Smart || normalizeClass(before.SpecialKind) != normalizeClass(after.SpecialKind) || !after.RecoveryManaged {
			return nil, nil, nil, nil, fmt.Errorf("再発行後の正式プレイリスト属性基準がありません: %s", before.Name)
		}
		collapsed := withoutPersistentIDs(before.TrackPersistentIDs, missingPrior)
		if len(collapsed) != len(after.TrackPersistentIDs) {
			return nil, nil, nil, nil, fmt.Errorf("先行削除後の基準曲数が一致しません: %s original-minus-prior=%d rebase=%d", before.Name, len(collapsed), len(after.TrackPersistentIDs))
		}
		for i, oldPID := range collapsed {
			currentPID := after.TrackPersistentIDs[i]
			if expected, target := currentByOriginal[oldPID]; target {
				if currentPID != expected {
					return nil, nil, nil, nil, fmt.Errorf("復元対象の再発行IDが元と同じ絶対位置にありません: %s position=%d old=%s expected=%s actual=%s", before.Name, i+1, oldPID, expected, currentPID)
				}
				continue
			}
			if existing, exists := reissued[oldPID]; exists && existing != currentPID {
				return nil, nil, nil, nil, fmt.Errorf("対象外IDの再発行対応がプレイリスト間で不一致です: old=%s first=%s current=%s", oldPID, existing, currentPID)
			}
			if old, exists := reissuedReverse[currentPID]; exists && old != oldPID {
				return nil, nil, nil, nil, fmt.Errorf("対象外IDの再発行対応が一対一ではありません: current=%s old1=%s old2=%s", currentPID, old, oldPID)
			}
			reissued[oldPID] = currentPID
			reissuedReverse[currentPID] = oldPID
		}
	}

	desiredByPlaylist := make(map[string][]string)
	insertionsByPlaylist := make(map[string][]PlaylistBatchInsertion)
	allNew := make(map[string]bool, len(stageNewByOriginal))
	for _, newPID := range stageNewByOriginal {
		allNew[newPID] = true
	}
	for _, id := range managedIDs {
		before := originalBaselines[id]
		after := rebaseBaselines[id]
		desired := make([]string, 0, len(before.TrackPersistentIDs))
		for position, oldPID := range before.TrackPersistentIDs {
			if newPID, target := stageNewByOriginal[oldPID]; target {
				desired = append(desired, newPID)
				insertionsByPlaylist[id] = append(insertionsByPlaylist[id], PlaylistBatchInsertion{Position: position + 1, OldPersistentID: oldPID, NewPersistentID: newPID})
				continue
			}
			currentPID, ok := reissued[oldPID]
			if !ok {
				return nil, nil, nil, nil, fmt.Errorf("対象外IDの現在対応がありません: %s old=%s", before.Name, oldPID)
			}
			desired = append(desired, currentPID)
		}
		expectedCurrent := withoutPersistentIDs(after.TrackPersistentIDs, currentTargetIDs)
		if !equalStringSlices(expectedCurrent, withoutPersistentIDs(desired, allNew)) {
			return nil, nil, nil, nil, fmt.Errorf("合成後順序から全251新IDを除いた結果が現在基準と一致しません: %s", before.Name)
		}
		desiredByPlaylist[id] = desired
	}
	for oldPID, newPID := range reissued {
		if oldPID != newPID {
			plan.ReissuedNonTargets = append(plan.ReissuedNonTargets, PlaylistReissuedID{OldPersistentID: oldPID, NewPersistentID: newPID})
		}
	}
	sort.Slice(plan.ReissuedNonTargets, func(i, j int) bool {
		return plan.ReissuedNonTargets[i].OldPersistentID < plan.ReissuedNonTargets[j].OldPersistentID
	})
	return rebaseBaselines, currentTargetIDs, desiredByPlaylist, insertionsByPlaylist, nil
}

func snapshotAudioIdentity(snapshot TargetRecoverySnapshot) string {
	return filepath.Clean(snapshot.SourcePath) + "\x00" + strings.ToLower(strings.TrimSpace(snapshot.SourceSHA256))
}

func sameSnapshotTrackIdentity(a, b TargetRecoverySnapshot) bool {
	return snapshotAudioIdentity(a) == snapshotAudioIdentity(b) &&
		a.Target.Name == b.Target.Name && a.Target.Artist == b.Target.Artist && a.Target.Album == b.Target.Album &&
		a.Target.Action == "restore_uploaded_from_local" && b.Target.Action == "restore_uploaded_from_local" &&
		a.Target.SourceConfidence == "high" && b.Target.SourceConfidence == "high" &&
		a.SourceDecodeChecked && b.SourceDecodeChecked
}

func parseDirectoryList(value string) ([]string, error) {
	parts := strings.Split(value, ",")
	if len(parts) < 2 {
		return nil, errors.New("--stage-runs は2件以上必要です")
	}
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		dir, err := canonicalExistingDir(strings.TrimSpace(part))
		if err != nil {
			return nil, err
		}
		result = append(result, dir)
	}
	return result, nil
}

func resolveStageRunDirs(csv, batchResultPath string) ([]string, error) {
	if strings.TrimSpace(batchResultPath) == "" {
		return parseDirectoryList(csv)
	}
	path, err := canonicalExistingFile(batchResultPath)
	if err != nil {
		return nil, err
	}
	var result StageRestoreBatchResult
	if err := readJSONFile(path, &result); err != nil {
		return nil, err
	}
	if result.SchemaVersion != 1 || result.Phase != "all_verified" || result.Total < 2 || result.Completed != result.Total || len(result.Entries) != result.Total {
		return nil, errors.New("完了済みのstage-restore-batch結果ではありません")
	}
	entries := append([]StageRestoreBatchResultEntry(nil), result.Entries...)
	sort.Slice(entries, func(i, j int) bool { return entries[i].Index < entries[j].Index })
	runs := make([]string, 0, len(entries))
	for i, entry := range entries {
		if entry.Index != i+1 || !entry.Verified {
			return nil, fmt.Errorf("stage batch結果の順序または検証状態が不正です: index=%d", entry.Index)
		}
		dir, err := canonicalExistingDir(entry.RunDir)
		if err != nil {
			return nil, err
		}
		var item StageRestoreResult
		if err := readJSONFile(filepath.Join(dir, "restore-result.json"), &item); err != nil {
			return nil, err
		}
		if item.Phase != "verified" || item.OldPersistentID != entry.OldPersistentID || item.NewPersistentID != entry.NewPersistentID || item.OldTrackStillPresent || !item.NewDecodeChecked {
			return nil, fmt.Errorf("個別stage結果がbatch結果と一致しません: %s", entry.OldPersistentID)
		}
		runs = append(runs, dir)
	}
	return runs, nil
}

func rebuildPlaylistBatchShadow(ctx context.Context, script string, plan PlaylistBatchPlanItem) (string, error) {
	args := []string{script, plan.SourcePersistentID, plan.ShadowName, plan.ParentPersistentID}
	for _, insertion := range plan.Insertions {
		args = append(args, fmt.Sprintf("%d", insertion.Position), insertion.NewPersistentID)
	}
	cmd := exec.CommandContext(ctx, "osascript", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("バッチ影プレイリスト作成に失敗しました: %s: %w: %s", plan.Name, err, strings.TrimSpace(stderr.String()))
	}
	fields := strings.Split(strings.TrimSpace(stdout.String()), "\t")
	if len(fields) < 2 || fields[0] == "" {
		return "", fmt.Errorf("バッチ影プレイリスト作成結果を解析できません: %q", stdout.String())
	}
	return fields[0], nil
}

func promotePlaylistBatchShadow(ctx context.Context, script string, plan PlaylistBatchPlanItem, shadowPID string) error {
	args := []string{script, plan.SourcePersistentID, shadowPID, plan.Name, plan.ShadowName, plan.BackupName, fmt.Sprintf("%d", plan.SourceCount), fmt.Sprintf("%d", plan.OriginalCount)}
	for _, insertion := range plan.Insertions {
		args = append(args, fmt.Sprintf("%d", insertion.Position), insertion.NewPersistentID)
	}
	cmd := exec.CommandContext(ctx, "osascript", args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("バッチ影プレイリスト昇格に失敗しました: %s: %w: %s", plan.Name, err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func replacePersistentIDs(ids []string, newByOld map[string]string) []string {
	result := append([]string(nil), ids...)
	for i, id := range result {
		if replacement, ok := newByOld[id]; ok {
			result[i] = replacement
		}
	}
	return result
}

func sameRestorePlaylistBatchPlan(a, b RestorePlaylistBatchPlan) bool {
	return a.SchemaVersion == b.SchemaVersion && a.CloudPendingAllowed == b.CloudPendingAllowed &&
		reflect.DeepEqual(a.SnapshotFiles, b.SnapshotFiles) && reflect.DeepEqual(a.RebaseSnapshotFiles, b.RebaseSnapshotFiles) &&
		a.PriorDeleteResult == b.PriorDeleteResult && a.PriorDeleteSHA256 == b.PriorDeleteSHA256 && reflect.DeepEqual(a.ReissuedNonTargets, b.ReissuedNonTargets) &&
		reflect.DeepEqual(a.Mappings, b.Mappings) && a.RebuildScript == b.RebuildScript && a.RebuildScriptSHA256 == b.RebuildScriptSHA256 &&
		a.PromoteScript == b.PromoteScript && a.PromoteScriptSHA256 == b.PromoteScriptSHA256 && reflect.DeepEqual(a.Playlists, b.Playlists)
}

func printRestorePlaylistBatchPlan(plan *RestorePlaylistBatchPlan) {
	fmt.Println("=== 正式プレイリスト・バッチ影復元計画 ===")
	if len(plan.RebaseSnapshotFiles) != 0 {
		fmt.Printf("同期ID再発行を合成: 元=%d件 現在=%d件 先行削除結果=%s 対象外ID置換=%d件\n", len(plan.SnapshotFiles), len(plan.RebaseSnapshotFiles), plan.PriorDeleteResult, len(plan.ReissuedNonTargets))
	}
	for _, mapping := range plan.Mappings {
		fmt.Printf("置換: %s -> %s (%s)\n", mapping.OldPersistentID, mapping.NewPersistentID, mapping.NewCloudStatus)
	}
	for _, playlist := range plan.Playlists {
		fmt.Printf("正式: %s PID=%s 現在=%d 復元後=%d 挿入=%d件\n", playlist.Name, playlist.SourcePersistentID, playlist.SourceCount, playlist.OriginalCount, len(playlist.Insertions))
		for _, insertion := range playlist.Insertions {
			fmt.Printf("  位置%d: %s -> %s\n", insertion.Position, insertion.OldPersistentID, insertion.NewPersistentID)
		}
	}
}
