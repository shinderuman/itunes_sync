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

type DeleteResurrectedCloudConfig struct {
	SnapshotManifest   string
	StageResultJSON    string
	MetadataResultJSON string
	OutputDir          string
	Execute            bool
}

type DeleteResurrectedCloudPlanEntry struct {
	Index           int    `json:"index"`
	OldPersistentID string `json:"old_persistent_id"`
	NewPersistentID string `json:"new_persistent_id"`
	Name            string `json:"name"`
	Artist          string `json:"artist"`
	Album           string `json:"album"`
}

type DeleteResurrectedCloudPlan struct {
	SchemaVersion          int                               `json:"schema_version"`
	CreatedAt              time.Time                         `json:"created_at"`
	ExecuteRequested       bool                              `json:"execute_requested"`
	SnapshotManifest       string                            `json:"snapshot_manifest"`
	SnapshotManifestSHA256 string                            `json:"snapshot_manifest_sha256"`
	StageResultJSON        string                            `json:"stage_result_json"`
	StageResultSHA256      string                            `json:"stage_result_sha256"`
	MetadataResultJSON     string                            `json:"metadata_result_json"`
	MetadataResultSHA256   string                            `json:"metadata_result_sha256"`
	DeleteScript           string                            `json:"delete_script"`
	DeleteScriptSHA256     string                            `json:"delete_script_sha256"`
	Entries                []DeleteResurrectedCloudPlanEntry `json:"entries"`
	Playlists              []BatchDeletePlaylistPlan         `json:"playlists"`
	SafetyChecks           []string                          `json:"safety_checks"`
}

type DeleteResurrectedCloudResultEntry struct {
	Index            int       `json:"index"`
	OldPersistentID  string    `json:"old_persistent_id"`
	NewPersistentID  string    `json:"new_persistent_id"`
	DeletionAttempts int       `json:"deletion_attempts"`
	OldAbsent        bool      `json:"old_absent"`
	VerifiedAt       time.Time `json:"verified_at"`
}

type DeleteResurrectedCloudResult struct {
	SchemaVersion  int                                 `json:"schema_version"`
	StartedAt      time.Time                           `json:"started_at"`
	UpdatedAt      time.Time                           `json:"updated_at"`
	FinishedAt     time.Time                           `json:"finished_at,omitempty"`
	Phase          string                              `json:"phase"`
	Total          int                                 `json:"total"`
	PresentBefore  int                                 `json:"present_before"`
	Deleted        int                                 `json:"deleted"`
	AlreadyAbsent  int                                 `json:"already_absent"`
	Entries        []DeleteResurrectedCloudResultEntry `json:"entries"`
	FinalPlaylists []PostDeletePlaylistResult          `json:"final_playlists,omitempty"`
}

func RunDeleteResurrectedCloud(ctx context.Context, cfg DeleteResurrectedCloudConfig) error {
	plan, targets, baselines, err := buildDeleteResurrectedCloudPlan(cfg)
	if err != nil {
		return err
	}
	output, err := canonicalFuturePath(cfg.OutputDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(output, 0o755); err != nil {
		return err
	}
	planPath := filepath.Join(output, "delete-resurrected-plan.json")
	resultPath := filepath.Join(output, "delete-resurrected-result.json")
	deletedAll := make(map[string]bool, len(plan.Entries))
	for _, entry := range plan.Entries {
		deletedAll[entry.OldPersistentID] = true
	}
	if _, err := validateBatchPlaylistsWithRetry(ctx, baselines, deletedAll, 45*time.Second); err != nil {
		return err
	}
	if !cfg.Execute {
		if _, err := os.Stat(planPath); err == nil {
			return fmt.Errorf("計画が既に存在します: %s", planPath)
		} else if !os.IsNotExist(err) {
			return err
		}
		present := 0
		absent := 0
		for i, entry := range plan.Entries {
			live, err := validateResurrectedPair(ctx, targets[i], entry)
			if err != nil {
				return err
			}
			if live.Count == 0 {
				absent++
			} else {
				present++
			}
		}
		if err := writeJSONAtomic(planPath, plan); err != nil {
			return err
		}
		fmt.Printf("再出現旧クラウド参照ドライラン: present=%d absent=%d、変更0件\n", present, absent)
		return nil
	}
	var approved DeleteResurrectedCloudPlan
	if err := readJSONFile(planPath, &approved); err != nil {
		return errors.New("先に同じ入力でドライランを実行してください")
	}
	if !sameDeleteResurrectedCloudPlan(approved, *plan) {
		return errors.New("ドライラン後に入力、対象ID、プレイリスト基準または削除スクリプトが変化しました")
	}
	result := DeleteResurrectedCloudResult{SchemaVersion: 1, StartedAt: time.Now(), UpdatedAt: time.Now(), Phase: "started", Total: len(plan.Entries)}
	prior := make(map[string]DeleteResurrectedCloudResultEntry)
	if _, err := os.Stat(resultPath); err == nil {
		if err := readJSONFile(resultPath, &result); err != nil {
			return err
		}
		for _, entry := range result.Entries {
			prior[entry.OldPersistentID] = entry
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	result.PresentBefore, result.Deleted, result.AlreadyAbsent = 0, 0, 0
	result.Entries = nil
	for _, entry := range plan.Entries {
		oldCount, err := validateResurrectedPairFast(ctx, entry)
		if err != nil {
			return err
		}
		item := prior[entry.OldPersistentID]
		item.Index, item.OldPersistentID, item.NewPersistentID = entry.Index, entry.OldPersistentID, entry.NewPersistentID
		if oldCount == 0 {
			result.AlreadyAbsent++
			item.OldAbsent = true
			item.VerifiedAt = time.Now()
			result.Entries = append(result.Entries, item)
			continue
		}
		result.PresentBefore++
		fmt.Printf("[%d/%d] 再出現旧参照を削除: %s (%s)\n", entry.Index, len(plan.Entries), entry.Name, entry.OldPersistentID)
		cmd := exec.CommandContext(ctx, "osascript", plan.DeleteScript, entry.OldPersistentID, entry.Name, "uploaded")
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("再出現旧参照の削除: %s: %w: %s", entry.Name, err, strings.TrimSpace(stderr.String()))
		}
		if _, err := waitForTargetAbsent(ctx, entry.OldPersistentID, 30*time.Second); err != nil {
			return err
		}
		item.DeletionAttempts++
		item.OldAbsent = true
		item.VerifiedAt = time.Now()
		result.Deleted++
		result.Entries = append(result.Entries, item)
		result.UpdatedAt = time.Now()
		result.Phase = fmt.Sprintf("checked_%d_of_%d", len(result.Entries), result.Total)
		if err := writeJSONAtomic(resultPath, result); err != nil {
			return err
		}
	}
	checks, err := validateBatchPlaylistsWithRetry(ctx, baselines, deletedAll, 45*time.Second)
	if err != nil {
		return err
	}
	result.FinalPlaylists = checks
	result.Phase = "all_old_absent_and_playlists_verified"
	result.FinishedAt = time.Now()
	result.UpdatedAt = result.FinishedAt
	if err := writeJSONAtomic(resultPath, result); err != nil {
		return err
	}
	fmt.Printf("再出現旧参照処理完了: deleted=%d already_absent=%d total=%d\n", result.Deleted, result.AlreadyAbsent, result.Total)
	return nil
}

func validateResurrectedPairFast(ctx context.Context, entry DeleteResurrectedCloudPlanEntry) (int, error) {
	pair, err := inspectTrackPair(ctx, entry.OldPersistentID, entry.NewPersistentID)
	if err != nil {
		return 0, err
	}
	if pair.New.Count != 1 || normalizeClass(pair.New.ClassName) != "filetrack" || strings.TrimSpace(pair.New.Location) == "" {
		return 0, fmt.Errorf("完全検証済み新ローカル曲がMusic上で変化しました: %s", entry.Name)
	}
	if _, err := canonicalExistingFile(pair.New.Location); err != nil {
		return 0, err
	}
	if pair.Old.Count == 0 {
		return 0, nil
	}
	if pair.Old.Count != 1 || normalizeClass(pair.Old.ClassName) != "sharedtrack" || strings.ToLower(strings.TrimSpace(pair.Old.CloudStatus)) != "uploaded" || strings.TrimSpace(pair.Old.Location) != "" {
		return 0, fmt.Errorf("再出現旧参照が安全なuploaded shared trackではありません: %s count=%d class=%s status=%s", entry.Name, pair.Old.Count, pair.Old.ClassName, pair.Old.CloudStatus)
	}
	return 1, nil
}

func buildDeleteResurrectedCloudPlan(cfg DeleteResurrectedCloudConfig) (*DeleteResurrectedCloudPlan, []loadedBatchTarget, map[string]LivePlaylistSnapshot, error) {
	manifest, err := canonicalExistingFile(cfg.SnapshotManifest)
	if err != nil {
		return nil, nil, nil, err
	}
	stagePath, err := canonicalExistingFile(cfg.StageResultJSON)
	if err != nil {
		return nil, nil, nil, err
	}
	metadataPath, err := canonicalExistingFile(cfg.MetadataResultJSON)
	if err != nil {
		return nil, nil, nil, err
	}
	deleteScript, err := canonicalExistingFile(filepath.Join("scripts", "delete_verified_cloud_track.applescript"))
	if err != nil {
		return nil, nil, nil, err
	}
	paths, err := resolveSnapshotPaths("", manifest)
	if err != nil {
		return nil, nil, nil, err
	}
	var stage StageRestoreBatchResult
	if err := readJSONFile(stagePath, &stage); err != nil {
		return nil, nil, nil, err
	}
	var metadata SalvageMetadataRestoreResult
	if err := readJSONFile(metadataPath, &metadata); err != nil {
		return nil, nil, nil, err
	}
	if stage.Phase != "all_verified" || stage.Completed != len(paths) || metadata.Phase != "all_metadata_and_audio_verified" || metadata.Completed != len(paths) {
		return nil, nil, nil, errors.New("完全検証済みstage/metadata結果ではありません")
	}
	stageByOld := make(map[string]StageRestoreBatchResultEntry)
	for _, entry := range stage.Entries {
		stageByOld[entry.OldPersistentID] = entry
	}
	metadataByNew := make(map[string]bool)
	for _, entry := range metadata.Entries {
		metadataByNew[entry.NewPersistentID] = true
	}
	plan := &DeleteResurrectedCloudPlan{SchemaVersion: 1, CreatedAt: time.Now(), ExecuteRequested: cfg.Execute, SnapshotManifest: manifest, StageResultJSON: stagePath, MetadataResultJSON: metadataPath, DeleteScript: deleteScript,
		SafetyChecks: []string{"正式プレイリストは旧163 ID除外後の保存済み順序と完全一致", "新IDは完全検証済みローカルfile track・元メタデータ一致", "旧IDがuploaded shared track・ローカル場所なし・通常プレイリスト所属0件の場合だけ削除", "Persistent ID指定で新IDを削除対象にしない"}}
	for target, path := range map[*string]string{&plan.SnapshotManifestSHA256: manifest, &plan.StageResultSHA256: stagePath, &plan.MetadataResultSHA256: metadataPath, &plan.DeleteScriptSHA256: deleteScript} {
		*target, err = sha256File(path)
		if err != nil {
			return nil, nil, nil, err
		}
	}
	baselines := make(map[string]LivePlaylistSnapshot)
	var targets []loadedBatchTarget
	for i, path := range paths {
		var snapshot TargetRecoverySnapshot
		if err := readJSONFile(path, &snapshot); err != nil {
			return nil, nil, nil, err
		}
		staged, ok := stageByOld[snapshot.Target.PersistentID]
		if !ok || !metadataByNew[staged.NewPersistentID] {
			return nil, nil, nil, fmt.Errorf("旧IDに対応する完全検証済み新IDがありません: %s", snapshot.Target.PersistentID)
		}
		targets = append(targets, loadedBatchTarget{Path: path, Snapshot: snapshot})
		plan.Entries = append(plan.Entries, DeleteResurrectedCloudPlanEntry{Index: i + 1, OldPersistentID: snapshot.Target.PersistentID, NewPersistentID: staged.NewPersistentID, Name: snapshot.Target.Name, Artist: snapshot.Target.Artist, Album: snapshot.Target.Album})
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
	playlistIDs := make([]string, 0, len(baselines))
	for id := range baselines {
		playlistIDs = append(playlistIDs, id)
	}
	sort.Strings(playlistIDs)
	for _, id := range playlistIDs {
		p := baselines[id]
		plan.Playlists = append(plan.Playlists, BatchDeletePlaylistPlan{Name: p.Name, PersistentID: id, ParentPersistentID: p.ParentPersistentID, TrackCount: p.TrackCount, OrderSHA256: p.OrderSHA256, RecoveryManaged: p.RecoveryManaged})
	}
	return plan, targets, baselines, nil
}

func validateResurrectedPair(ctx context.Context, target loadedBatchTarget, entry DeleteResurrectedCloudPlanEntry) (LiveTargetSnapshot, error) {
	newLive, err := inspectTargetAndPlaylists(ctx, entry.NewPersistentID)
	if err != nil {
		return LiveTargetSnapshot{}, err
	}
	if newLive.Count != 1 || normalizeClass(newLive.ClassName) != "filetrack" || strings.TrimSpace(newLive.Location) == "" || newLive.Name != entry.Name || newLive.Artist != entry.Artist || newLive.Album != entry.Album {
		return LiveTargetSnapshot{}, fmt.Errorf("完全検証済み新ローカル曲がMusic上で変化しました: %s", entry.Name)
	}
	if _, err := canonicalExistingFile(newLive.Location); err != nil {
		return LiveTargetSnapshot{}, err
	}
	live, err := inspectTargetAndPlaylists(ctx, entry.OldPersistentID)
	if err != nil {
		return LiveTargetSnapshot{}, err
	}
	if live.Count == 0 {
		return live, nil
	}
	if err := validateLiveTarget(target.Snapshot.Target, live); err != nil {
		return LiveTargetSnapshot{}, err
	}
	if len(live.Memberships) != 0 {
		return LiveTargetSnapshot{}, fmt.Errorf("再出現旧参照が通常プレイリストに所属しています: %s count=%d", entry.Name, len(live.Memberships))
	}
	return live, nil
}

func sameDeleteResurrectedCloudPlan(a, b DeleteResurrectedCloudPlan) bool {
	a.CreatedAt, b.CreatedAt = time.Time{}, time.Time{}
	a.ExecuteRequested, b.ExecuteRequested = false, false
	return reflect.DeepEqual(a, b)
}
