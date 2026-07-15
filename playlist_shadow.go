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
	"strings"
	"time"
)

type RestorePlaylistShadowConfig struct {
	SnapshotJSON string
	StageRunDir  string
	OutputDir    string
	Label        string
	Execute      bool
}

type PlaylistShadowPlan struct {
	Name               string `json:"name"`
	SourcePersistentID string `json:"source_persistent_id"`
	ParentPersistentID string `json:"parent_persistent_id,omitempty"`
	SourceCount        int    `json:"source_count"`
	SourceOrderSHA256  string `json:"source_order_sha256"`
	OriginalCount      int    `json:"original_count"`
	DesiredOrderSHA256 string `json:"desired_order_sha256"`
	InsertPositions    []int  `json:"insert_positions"`
	ShadowName         string `json:"shadow_name"`
	BackupName         string `json:"backup_name"`
}

type RestorePlaylistShadowPlan struct {
	SchemaVersion       int                  `json:"schema_version"`
	CreatedAt           time.Time            `json:"created_at"`
	ExecuteRequested    bool                 `json:"execute_requested"`
	SnapshotJSON        string               `json:"snapshot_json"`
	SnapshotSHA256      string               `json:"snapshot_sha256"`
	StageRunDir         string               `json:"stage_run_dir"`
	StagePlanSHA256     string               `json:"stage_plan_sha256"`
	StageResultSHA256   string               `json:"stage_result_sha256"`
	RebuildScript       string               `json:"rebuild_script"`
	RebuildSHA256       string               `json:"rebuild_script_sha256"`
	PromoteScript       string               `json:"promote_script"`
	PromoteSHA256       string               `json:"promote_script_sha256"`
	OldPersistentID     string               `json:"old_persistent_id"`
	NewPersistentID     string               `json:"new_persistent_id"`
	NewLocation         string               `json:"new_location"`
	ExpectedAudioSHA256 string               `json:"expected_audio_sha256"`
	NewCloudStatus      string               `json:"new_cloud_status"`
	Playlists           []PlaylistShadowPlan `json:"playlists"`
	SafetyChecks        []string             `json:"safety_checks"`
}

type PlaylistShadowResult struct {
	Name                      string `json:"name"`
	OldSourcePersistentID     string `json:"old_source_persistent_id"`
	ShadowPersistentID        string `json:"shadow_persistent_id"`
	FinalOfficialPersistentID string `json:"final_official_persistent_id,omitempty"`
	FinalHoldingPersistentID  string `json:"final_holding_persistent_id,omitempty"`
	FinalOfficialName         string `json:"final_official_name,omitempty"`
	FinalHoldingName          string `json:"final_holding_name,omitempty"`
	ExpectedCount             int    `json:"expected_count"`
	ActualCount               int    `json:"actual_count"`
	ExpectedOrderSHA256       string `json:"expected_order_sha256"`
	ActualOrderSHA256         string `json:"actual_order_sha256"`
	ExactOrderVerified        bool   `json:"exact_order_verified"`
	Promoted                  bool   `json:"promoted"`
}

type RestorePlaylistShadowResult struct {
	SchemaVersion   int                    `json:"schema_version"`
	StartedAt       time.Time              `json:"started_at"`
	FinishedAt      time.Time              `json:"finished_at"`
	Phase           string                 `json:"phase"`
	Error           string                 `json:"error,omitempty"`
	OldPersistentID string                 `json:"old_persistent_id"`
	NewPersistentID string                 `json:"new_persistent_id"`
	Playlists       []PlaylistShadowResult `json:"playlists"`
}

func RunRestorePlaylistShadow(ctx context.Context, cfg RestorePlaylistShadowConfig) (returnErr error) {
	snapshotPath, err := canonicalExistingFile(cfg.SnapshotJSON)
	if err != nil {
		return fmt.Errorf("snapshot: %w", err)
	}
	stageRun, err := canonicalExistingDir(cfg.StageRunDir)
	if err != nil {
		return fmt.Errorf("stage-run: %w", err)
	}
	output, err := canonicalFuturePath(cfg.OutputDir)
	if err != nil {
		return err
	}
	rebuildScript, err := canonicalExistingFile(filepath.Join("scripts", "rebuild_playlist_shadow.applescript"))
	if err != nil {
		return err
	}
	promoteScript, err := canonicalExistingFile(filepath.Join("scripts", "promote_playlist_shadow.applescript"))
	if err != nil {
		return err
	}
	plan, snapshot, err := buildRestorePlaylistShadowPlan(ctx, snapshotPath, stageRun, rebuildScript, promoteScript, cfg.Label, cfg.Execute)
	if err != nil {
		return err
	}
	planPath := filepath.Join(output, "playlist-shadow-plan.json")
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
		printRestorePlaylistShadowPlan(plan)
		fmt.Println("ドライラン完了: Music、音源、プレイリストへの変更は0件です。")
		return nil
	}
	var approved RestorePlaylistShadowPlan
	if err := readJSONFile(planPath, &approved); err != nil {
		return errors.New("先に同じ引数でドライランを実行してください")
	}
	if !sameRestorePlaylistShadowPlan(approved, *plan) {
		return errors.New("ドライラン後に対象曲、音源、スクリプト、または正式プレイリスト状態が変化しました。再ドライランが必要です")
	}
	resultPath := filepath.Join(output, "playlist-shadow-result.json")
	if _, err := os.Stat(resultPath); err == nil {
		return errors.New("影プレイリスト実行記録が既に存在します。二重実行を拒否します")
	} else if !os.IsNotExist(err) {
		return err
	}
	result := RestorePlaylistShadowResult{
		SchemaVersion: 1, StartedAt: time.Now(), Phase: "started",
		OldPersistentID: plan.OldPersistentID, NewPersistentID: plan.NewPersistentID,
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

	// Build and verify every shadow before renaming any official playlist.
	for _, playlistPlan := range plan.Playlists {
		shadowPID, err := rebuildSinglePlaylistShadow(ctx, rebuildScript, playlistPlan, plan.NewPersistentID)
		if err != nil {
			return err
		}
		desired := desiredPlaylistIDs(snapshot, playlistPlan.SourcePersistentID, plan.OldPersistentID, plan.NewPersistentID)
		inspected, err := inspectSpecificPlaylists(ctx, []string{shadowPID})
		if err != nil {
			return err
		}
		if len(inspected) != 1 || inspected[0].Count != 1 {
			return fmt.Errorf("影プレイリストを一意に取得できません: %s", playlistPlan.ShadowName)
		}
		actualHash := playlistOrderSHA256(inspected[0].TrackPersistentIDs)
		entry := PlaylistShadowResult{
			Name: playlistPlan.Name, OldSourcePersistentID: playlistPlan.SourcePersistentID,
			ShadowPersistentID: shadowPID, ExpectedCount: len(desired), ActualCount: len(inspected[0].TrackPersistentIDs),
			ExpectedOrderSHA256: playlistPlan.DesiredOrderSHA256, ActualOrderSHA256: actualHash,
			ExactOrderVerified: equalStringSlices(desired, inspected[0].TrackPersistentIDs),
		}
		result.Playlists = append(result.Playlists, entry)
		if !entry.ExactOrderVerified {
			return fmt.Errorf("影プレイリストの全順序が一致しません。正式プレイリストは改名しません: %s", playlistPlan.Name)
		}
	}
	result.Phase = "all_shadows_verified"
	if err := writeJSONAtomic(resultPath, result); err != nil {
		return err
	}

	for i, playlistPlan := range plan.Playlists {
		entry := &result.Playlists[i]
		if err := promoteSinglePlaylistShadow(ctx, promoteScript, playlistPlan, entry.ShadowPersistentID, plan.NewPersistentID); err != nil {
			return err
		}
		inspected, err := inspectSpecificPlaylists(ctx, []string{entry.ShadowPersistentID, playlistPlan.SourcePersistentID})
		if err != nil {
			return err
		}
		if len(inspected) != 2 || inspected[0].Count != 1 || inspected[1].Count != 1 {
			return fmt.Errorf("昇格後プレイリストを取得できません: %s", playlistPlan.Name)
		}
		if inspected[0].Name != playlistPlan.Name || inspected[1].Name != playlistPlan.BackupName {
			return fmt.Errorf("昇格後プレイリスト名が一致しません: %s", playlistPlan.Name)
		}
		desired := desiredPlaylistIDs(snapshot, playlistPlan.SourcePersistentID, plan.OldPersistentID, plan.NewPersistentID)
		if !equalStringSlices(desired, inspected[0].TrackPersistentIDs) {
			return fmt.Errorf("昇格後の正式プレイリスト全順序が一致しません: %s", playlistPlan.Name)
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
		fmt.Printf("正式プレイリスト復元成功: %s PID=%s 曲数=%d 順序SHA-256=%s\n", playlist.Name, playlist.FinalOfficialPersistentID, playlist.ActualCount, playlist.ActualOrderSHA256)
	}
	return nil
}

func buildRestorePlaylistShadowPlan(ctx context.Context, snapshotPath, stageRun, rebuildScript, promoteScript, label string, execute bool) (*RestorePlaylistShadowPlan, TargetRecoverySnapshot, error) {
	var snapshot TargetRecoverySnapshot
	if err := readJSONFile(snapshotPath, &snapshot); err != nil {
		return nil, TargetRecoverySnapshot{}, err
	}
	var stagePlan StageRestorePlan
	stagePlanPath := filepath.Join(stageRun, "restore-plan.json")
	if err := readJSONFile(stagePlanPath, &stagePlan); err != nil {
		return nil, TargetRecoverySnapshot{}, err
	}
	var stageResult StageRestoreResult
	stageResultPath := filepath.Join(stageRun, "restore-result.json")
	if err := readJSONFile(stageResultPath, &stageResult); err != nil {
		return nil, TargetRecoverySnapshot{}, err
	}
	if stagePlan.OldTrack == nil || stagePlan.OldTrack.PersistentID != snapshot.Target.PersistentID || !stagePlan.ExpectOldRemoved {
		return nil, TargetRecoverySnapshot{}, errors.New("削除済み旧IDを対象にしたstage-restore計画ではありません")
	}
	if stageResult.Phase != "verified" || !stageResult.NewDecodeChecked || stageResult.OldTrackStillPresent {
		return nil, TargetRecoverySnapshot{}, errors.New("stage-restoreの音源検証が完了していません")
	}
	if stagePlan.SourceSHA256 != snapshot.SourceSHA256 || stageResult.NewLocationSHA256 != snapshot.SourceSHA256 {
		return nil, TargetRecoverySnapshot{}, errors.New("スナップショット、stage計画、Music追加後音源のSHA-256が一致しません")
	}
	pair, err := inspectTrackPair(ctx, snapshot.Target.PersistentID, stageResult.NewPersistentID)
	if err != nil {
		return nil, TargetRecoverySnapshot{}, err
	}
	if pair.Old.Count != 0 || pair.New.Count != 1 || normalizeClass(pair.New.ClassName) != "filetrack" || pair.New.Location == "" {
		return nil, TargetRecoverySnapshot{}, fmt.Errorf("旧IDまたは新IDのMusic状態が不正です: old=%d new=%d class=%s", pair.Old.Count, pair.New.Count, pair.New.ClassName)
	}
	cloudStatus := strings.ToLower(strings.TrimSpace(pair.New.CloudStatus))
	if cloudStatus != "uploaded" && cloudStatus != "matched" {
		return nil, TargetRecoverySnapshot{}, fmt.Errorf("新曲のクラウド同期が完了していません: status=%s", pair.New.CloudStatus)
	}
	location, err := canonicalExistingFile(pair.New.Location)
	if err != nil {
		return nil, TargetRecoverySnapshot{}, err
	}
	hash, err := sha256File(location)
	if err != nil {
		return nil, TargetRecoverySnapshot{}, err
	}
	if hash != snapshot.SourceSHA256 {
		return nil, TargetRecoverySnapshot{}, errors.New("現在のMusic音源SHA-256がスナップショットと一致しません")
	}
	if err := verifyAudioDecode(ctx, location); err != nil {
		return nil, TargetRecoverySnapshot{}, err
	}

	plan := &RestorePlaylistShadowPlan{
		SchemaVersion: 1, CreatedAt: time.Now(), ExecuteRequested: execute,
		SnapshotJSON: snapshotPath, StageRunDir: stageRun,
		OldPersistentID: snapshot.Target.PersistentID, NewPersistentID: stageResult.NewPersistentID,
		NewLocation: location, ExpectedAudioSHA256: hash, NewCloudStatus: cloudStatus,
		RebuildScript: rebuildScript, PromoteScript: promoteScript,
		SafetyChecks: []string{
			"旧IDは0件、新IDは同期済みのfile trackでSHA-256一致・全編デコード成功",
			"正式プレイリストは削除前順序から旧IDだけを除いた状態と完全一致",
			"全影プレイリストの全ID順序を検証するまで正式プレイリストを改名しない",
			"昇格後も正式名・親フォルダ・曲数・全ID順序を再検証する",
		},
	}
	for path, destination := range map[string]*string{
		snapshotPath: &plan.SnapshotSHA256, stagePlanPath: &plan.StagePlanSHA256,
		stageResultPath: &plan.StageResultSHA256, rebuildScript: &plan.RebuildSHA256, promoteScript: &plan.PromoteSHA256,
	} {
		value, err := sha256File(path)
		if err != nil {
			return nil, TargetRecoverySnapshot{}, err
		}
		*destination = value
	}

	managed := make([]LivePlaylistSnapshot, 0)
	for _, before := range snapshot.Live.Memberships {
		if before.RecoveryManaged {
			managed = append(managed, before)
		}
	}
	if len(managed) == 0 {
		return nil, TargetRecoverySnapshot{}, errors.New("復元対象の正式プレイリストがありません")
	}
	inspected, err := inspectSpecificPlaylists(ctx, playlistIDs(managed))
	if err != nil {
		return nil, TargetRecoverySnapshot{}, err
	}
	if len(inspected) != len(managed) {
		return nil, TargetRecoverySnapshot{}, errors.New("正式プレイリストの読み取り件数が一致しません")
	}
	byID := make(map[string]playlistInspection, len(inspected))
	for _, item := range inspected {
		byID[item.PersistentID] = item
	}
	for _, before := range managed {
		current, ok := byID[before.PersistentID]
		if !ok || current.Count != 1 || current.Name != before.Name || current.ParentPersistentID != before.ParentPersistentID || current.Smart || normalizeClass(current.SpecialKind) != "none" {
			return nil, TargetRecoverySnapshot{}, fmt.Errorf("正式プレイリスト属性が削除前から変化しました: %s", before.Name)
		}
		expectedCurrent := withoutPersistentID(before.TrackPersistentIDs, snapshot.Target.PersistentID)
		if !equalStringSlices(expectedCurrent, current.TrackPersistentIDs) {
			return nil, TargetRecoverySnapshot{}, fmt.Errorf("正式プレイリストが旧IDだけを除いた順序ではありません: %s", before.Name)
		}
		if containsPersistentID(current.TrackPersistentIDs, stageResult.NewPersistentID) {
			return nil, TargetRecoverySnapshot{}, fmt.Errorf("新IDが正式プレイリストへ既に混入しています: %s", before.Name)
		}
		desired := replacePersistentID(before.TrackPersistentIDs, snapshot.Target.PersistentID, stageResult.NewPersistentID)
		plan.Playlists = append(plan.Playlists, PlaylistShadowPlan{
			Name: before.Name, SourcePersistentID: before.PersistentID, ParentPersistentID: before.ParentPersistentID,
			SourceCount: len(current.TrackPersistentIDs), SourceOrderSHA256: playlistOrderSHA256(current.TrackPersistentIDs),
			OriginalCount: len(before.TrackPersistentIDs), DesiredOrderSHA256: playlistOrderSHA256(desired),
			InsertPositions: append([]int(nil), before.TargetPositions...),
			ShadowName:      before.Name + "（復元検証 " + label + "）",
			BackupName:      before.Name + "（復元前・保持 " + label + "）",
		})
	}
	return plan, snapshot, nil
}

func rebuildSinglePlaylistShadow(ctx context.Context, script string, plan PlaylistShadowPlan, newPersistentID string) (string, error) {
	if len(plan.InsertPositions) != 1 {
		return "", fmt.Errorf("1曲影復元は挿入位置1件だけに対応します: %s positions=%v", plan.Name, plan.InsertPositions)
	}
	cmd := exec.CommandContext(ctx, "osascript", script, plan.SourcePersistentID, newPersistentID, plan.ShadowName, plan.ParentPersistentID, fmt.Sprintf("%d", plan.InsertPositions[0]))
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("影プレイリスト作成に失敗しました: %s: %w: %s", plan.Name, err, strings.TrimSpace(stderr.String()))
	}
	fields := strings.Split(strings.TrimSpace(stdout.String()), "\t")
	if len(fields) < 2 || strings.TrimSpace(fields[0]) == "" {
		return "", fmt.Errorf("影プレイリスト作成結果を解析できません: %q", stdout.String())
	}
	return strings.TrimSpace(fields[0]), nil
}

func promoteSinglePlaylistShadow(ctx context.Context, script string, plan PlaylistShadowPlan, shadowPersistentID, newPersistentID string) error {
	if len(plan.InsertPositions) != 1 {
		return errors.New("挿入位置が1件ではありません")
	}
	cmd := exec.CommandContext(ctx, "osascript", script,
		plan.SourcePersistentID, shadowPersistentID, newPersistentID, plan.Name, plan.ShadowName, plan.BackupName,
		fmt.Sprintf("%d", plan.SourceCount), fmt.Sprintf("%d", plan.OriginalCount), fmt.Sprintf("%d", plan.InsertPositions[0]))
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("影プレイリストの昇格に失敗しました: %s: %w: %s", plan.Name, err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func desiredPlaylistIDs(snapshot TargetRecoverySnapshot, playlistPersistentID, oldPersistentID, newPersistentID string) []string {
	for _, playlist := range snapshot.Live.Memberships {
		if playlist.PersistentID == playlistPersistentID {
			return replacePersistentID(playlist.TrackPersistentIDs, oldPersistentID, newPersistentID)
		}
	}
	return nil
}

func replacePersistentID(ids []string, oldPersistentID, newPersistentID string) []string {
	result := append([]string(nil), ids...)
	for i, id := range result {
		if id == oldPersistentID {
			result[i] = newPersistentID
		}
	}
	return result
}

func containsPersistentID(ids []string, persistentID string) bool {
	for _, id := range ids {
		if id == persistentID {
			return true
		}
	}
	return false
}

func sameRestorePlaylistShadowPlan(a, b RestorePlaylistShadowPlan) bool {
	return a.SchemaVersion == b.SchemaVersion && a.SnapshotJSON == b.SnapshotJSON && a.SnapshotSHA256 == b.SnapshotSHA256 &&
		a.StageRunDir == b.StageRunDir && a.StagePlanSHA256 == b.StagePlanSHA256 && a.StageResultSHA256 == b.StageResultSHA256 &&
		a.RebuildScript == b.RebuildScript && a.RebuildSHA256 == b.RebuildSHA256 && a.PromoteScript == b.PromoteScript &&
		a.PromoteSHA256 == b.PromoteSHA256 && a.OldPersistentID == b.OldPersistentID && a.NewPersistentID == b.NewPersistentID &&
		a.NewLocation == b.NewLocation && a.ExpectedAudioSHA256 == b.ExpectedAudioSHA256 && a.NewCloudStatus == b.NewCloudStatus &&
		reflect.DeepEqual(a.Playlists, b.Playlists)
}

func printRestorePlaylistShadowPlan(plan *RestorePlaylistShadowPlan) {
	fmt.Println("=== 正式プレイリスト影復元計画 ===")
	fmt.Printf("旧ID: %s（0件）\n", plan.OldPersistentID)
	fmt.Printf("新ID: %s (%s)\n", plan.NewPersistentID, plan.NewCloudStatus)
	fmt.Printf("音源: %s\n", plan.NewLocation)
	for _, playlist := range plan.Playlists {
		fmt.Printf("正式: %s PID=%s 現在=%d 復元後=%d 挿入位置=%v\n", playlist.Name, playlist.SourcePersistentID, playlist.SourceCount, playlist.OriginalCount, playlist.InsertPositions)
		fmt.Printf("  影: %s\n", playlist.ShadowName)
		fmt.Printf("  旧正式の保持名: %s\n", playlist.BackupName)
	}
}
