package main

import (
	"bytes"
	"context"
	"encoding/json"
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

type StageRestoreBatchConfig struct {
	AuditJSON        string
	SnapshotManifest string
	OutputDir        string
	StagingPlaylist  string
	Execute          bool
}

type StageRestoreBatchPlanEntry struct {
	Index           int    `json:"index"`
	OldPersistentID string `json:"old_persistent_id"`
	Name            string `json:"name"`
	SourcePath      string `json:"source_path"`
	SourceSHA256    string `json:"source_sha256"`
	DestinationPath string `json:"destination_path"`
	CopyRequired    bool   `json:"copy_required"`
	RunDir          string `json:"run_dir"`
}

type StageRestoreBatchPlan struct {
	SchemaVersion          int                          `json:"schema_version"`
	CreatedAt              time.Time                    `json:"created_at"`
	ExecuteRequested       bool                         `json:"execute_requested"`
	AuditJSON              string                       `json:"audit_json"`
	AuditSHA256            string                       `json:"audit_sha256"`
	SnapshotManifest       string                       `json:"snapshot_manifest"`
	SnapshotManifestSHA256 string                       `json:"snapshot_manifest_sha256"`
	StagingPlaylist        string                       `json:"staging_playlist"`
	Entries                []StageRestoreBatchPlanEntry `json:"entries"`
	SafetyChecks           []string                     `json:"safety_checks"`
}

type StageRestoreBatchResultEntry struct {
	Index           int       `json:"index"`
	OldPersistentID string    `json:"old_persistent_id"`
	NewPersistentID string    `json:"new_persistent_id"`
	RunDir          string    `json:"run_dir"`
	CompletedAt     time.Time `json:"completed_at"`
	Verified        bool      `json:"verified"`
}

type StageRestoreBatchResult struct {
	SchemaVersion int                            `json:"schema_version"`
	StartedAt     time.Time                      `json:"started_at"`
	UpdatedAt     time.Time                      `json:"updated_at"`
	FinishedAt    time.Time                      `json:"finished_at,omitempty"`
	Phase         string                         `json:"phase"`
	Total         int                            `json:"total"`
	Completed     int                            `json:"completed"`
	Entries       []StageRestoreBatchResultEntry `json:"entries"`
}

func RunStageRestoreBatch(ctx context.Context, cfg StageRestoreBatchConfig) error {
	auditPath, err := canonicalExistingFile(cfg.AuditJSON)
	if err != nil {
		return err
	}
	manifestPath, err := canonicalExistingFile(cfg.SnapshotManifest)
	if err != nil {
		return err
	}
	snapshotPaths, err := resolveSnapshotPaths("", manifestPath)
	if err != nil {
		return err
	}
	output, err := canonicalFuturePath(cfg.OutputDir)
	if err != nil {
		return err
	}
	planPath := filepath.Join(output, "stage-batch-plan.json")
	resultPath := filepath.Join(output, "stage-batch-result.json")
	var plan *StageRestoreBatchPlan
	if cfg.Execute {
		if _, statErr := os.Stat(resultPath); statErr == nil {
			var approved StageRestoreBatchPlan
			if err := readJSONFile(planPath, &approved); err != nil {
				return err
			}
			if err := validateApprovedStageBatchInputs(ctx, approved, auditPath, manifestPath, snapshotPaths); err != nil {
				return err
			}
			plan = &approved
		} else if !os.IsNotExist(statErr) {
			return statErr
		}
	}
	if plan == nil {
		plan, err = buildStageRestoreBatchPlan(ctx, auditPath, manifestPath, snapshotPaths, output, cfg.StagingPlaylist, cfg.Execute)
		if err != nil {
			return err
		}
	}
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
		fmt.Printf("一括ステージ復元ドライラン完了: %d曲、Music・音源への変更0件\n", len(plan.Entries))
		return nil
	}
	var approved StageRestoreBatchPlan
	if err := readJSONFile(planPath, &approved); err != nil {
		return errors.New("先に同じ入力でstage-restore-batchドライランを実行してください")
	}
	if !sameStageRestoreBatchPlan(approved, *plan) {
		return errors.New("ドライラン後に監査、スナップショット、復元元、復元先または対象一覧が変化しました")
	}
	if err := verifyAllPersistentIDsAbsent(ctx, plan.Entries); err != nil {
		return err
	}
	result := StageRestoreBatchResult{SchemaVersion: 1, StartedAt: time.Now(), UpdatedAt: time.Now(), Phase: "started", Total: len(plan.Entries)}
	if _, err := os.Stat(resultPath); err == nil {
		if err := readJSONFile(resultPath, &result); err != nil {
			return err
		}
		if result.SchemaVersion != 1 || result.Total != len(plan.Entries) || result.Completed != len(result.Entries) {
			return errors.New("既存の一括ステージ結果が計画と一致しません")
		}
	} else if !os.IsNotExist(err) {
		return err
	} else if err := writeJSONAtomic(resultPath, result); err != nil {
		return err
	}
	completed := make(map[string]StageRestoreBatchResultEntry)
	for _, entry := range result.Entries {
		completed[entry.OldPersistentID] = entry
	}
	for _, entry := range plan.Entries {
		if prior, ok := completed[entry.OldPersistentID]; ok {
			if !prior.Verified || prior.RunDir != entry.RunDir {
				return fmt.Errorf("完了済み結果が計画と一致しません: %s", entry.OldPersistentID)
			}
			if err := RunStageVerify(ctx, StageVerifyConfig{RunDir: entry.RunDir}); err != nil {
				return fmt.Errorf("完了済み曲の再検証: %w", err)
			}
			continue
		}
		if _, err := os.Stat(filepath.Join(entry.RunDir, "restore-result.json")); err == nil {
			return fmt.Errorf("manifest未完了ですが個別実行結果があります。安全確認が必要です: %s", entry.RunDir)
		} else if !os.IsNotExist(err) {
			return err
		}
		live, err := inspectTargetAndPlaylists(ctx, entry.OldPersistentID)
		if err != nil {
			return err
		}
		if live.Count != 0 {
			return fmt.Errorf("追加直前に旧IDが再出現しました: %s count=%d", entry.OldPersistentID, live.Count)
		}
		fmt.Printf("\n=== 一括再登録 %d/%d: %s ===\n", entry.Index, len(plan.Entries), entry.Name)
		if err := RunStageRestore(ctx, StageRestoreConfig{
			AuditJSON: auditPath, PersistentID: entry.OldPersistentID, OutputDir: entry.RunDir,
			StagingPlaylist: plan.StagingPlaylist, ExpectOldRemoved: true, Execute: true,
		}); err != nil {
			return err
		}
		var item StageRestoreResult
		if err := readJSONFile(filepath.Join(entry.RunDir, "restore-result.json"), &item); err != nil {
			return err
		}
		if item.Phase != "verified" || item.OldTrackStillPresent || !item.NewDecodeChecked || item.NewLocationSHA256 != entry.SourceSHA256 {
			return fmt.Errorf("個別再登録結果が完全検証済みではありません: %s", entry.OldPersistentID)
		}
		result.Entries = append(result.Entries, StageRestoreBatchResultEntry{Index: entry.Index, OldPersistentID: entry.OldPersistentID, NewPersistentID: item.NewPersistentID, RunDir: entry.RunDir, CompletedAt: time.Now(), Verified: true})
		result.Completed = len(result.Entries)
		result.UpdatedAt = time.Now()
		result.Phase = fmt.Sprintf("completed_%d_of_%d", result.Completed, result.Total)
		if err := writeJSONAtomic(resultPath, result); err != nil {
			return err
		}
	}
	result.Phase = "all_verified"
	result.FinishedAt = time.Now()
	result.UpdatedAt = result.FinishedAt
	if err := writeJSONAtomic(resultPath, result); err != nil {
		return err
	}
	fmt.Printf("一括ステージ復元完了: %d/%d\n", result.Completed, result.Total)
	return nil
}

func buildStageRestoreBatchPlan(ctx context.Context, auditPath, manifestPath string, snapshotPaths []string, output, staging string, execute bool) (*StageRestoreBatchPlan, error) {
	if strings.TrimSpace(staging) == "" {
		return nil, errors.New("検証用プレイリスト名が空です")
	}
	auditHash, err := sha256File(auditPath)
	if err != nil {
		return nil, err
	}
	manifestHash, err := sha256File(manifestPath)
	if err != nil {
		return nil, err
	}
	plan := &StageRestoreBatchPlan{
		SchemaVersion: 1, CreatedAt: time.Now(), ExecuteRequested: execute, AuditJSON: auditPath, AuditSHA256: auditHash,
		SnapshotManifest: manifestPath, SnapshotManifestSHA256: manifestHash, StagingPlaylist: staging,
		SafetyChecks: []string{"全復元元SHA-256一致・全編デコード成功", "全旧Persistent IDは追加開始前に0件", "既存ファイルを上書きしない", "1曲ごとにMusic実ファイルSHA-256・全編デコードを再検証してcheckpoint保存"},
	}
	seenDestinations := make(map[string]string)
	for i, snapshotPath := range snapshotPaths {
		var snapshot TargetRecoverySnapshot
		if err := readJSONFile(snapshotPath, &snapshot); err != nil {
			return nil, err
		}
		runDir := filepath.Join(output, fmt.Sprintf("target-%03d-%s", i+1, snapshot.Target.PersistentID))
		stagePlan, err := BuildStageRestorePlan(StageRestoreConfig{
			AuditJSON: auditPath, PersistentID: snapshot.Target.PersistentID,
			OutputDir:       runDir,
			StagingPlaylist: staging, ExpectOldRemoved: true, Execute: execute,
		})
		if err != nil {
			return nil, err
		}
		if stagePlan.SourcePath != snapshot.SourcePath || stagePlan.SourceSHA256 != snapshot.SourceSHA256 {
			return nil, fmt.Errorf("監査と削除前スナップショットの復元元が一致しません: %s", snapshot.Target.PersistentID)
		}
		if err := verifyAudioDecode(ctx, stagePlan.SourcePath); err != nil {
			return nil, err
		}
		if other, exists := seenDestinations[stagePlan.DestinationPath]; exists {
			return nil, fmt.Errorf("復元先が対象間で重複します: %s と %s -> %s", other, snapshot.Target.PersistentID, stagePlan.DestinationPath)
		}
		seenDestinations[stagePlan.DestinationPath] = snapshot.Target.PersistentID
		plan.Entries = append(plan.Entries, StageRestoreBatchPlanEntry{Index: i + 1, OldPersistentID: snapshot.Target.PersistentID, Name: snapshot.Target.Name, SourcePath: stagePlan.SourcePath, SourceSHA256: stagePlan.SourceSHA256, DestinationPath: stagePlan.DestinationPath, CopyRequired: stagePlan.CopyRequired, RunDir: runDir})
	}
	sort.Slice(plan.Entries, func(i, j int) bool { return plan.Entries[i].Index < plan.Entries[j].Index })
	return plan, nil
}

func sameStageRestoreBatchPlan(a, b StageRestoreBatchPlan) bool {
	return a.SchemaVersion == b.SchemaVersion && a.AuditJSON == b.AuditJSON && a.AuditSHA256 == b.AuditSHA256 && a.SnapshotManifest == b.SnapshotManifest && a.SnapshotManifestSHA256 == b.SnapshotManifestSHA256 && a.StagingPlaylist == b.StagingPlaylist && reflect.DeepEqual(a.Entries, b.Entries)
}

func validateApprovedStageBatchInputs(ctx context.Context, plan StageRestoreBatchPlan, auditPath, manifestPath string, snapshotPaths []string) error {
	if plan.SchemaVersion != 1 || plan.AuditJSON != auditPath || plan.SnapshotManifest != manifestPath || len(plan.Entries) != len(snapshotPaths) {
		return errors.New("承認済み一括ステージ計画と現在の入力が一致しません")
	}
	auditHash, err := sha256File(auditPath)
	if err != nil || auditHash != plan.AuditSHA256 {
		return errors.New("承認後にaudit.jsonが変化しました")
	}
	manifestHash, err := sha256File(manifestPath)
	if err != nil || manifestHash != plan.SnapshotManifestSHA256 {
		return errors.New("承認後にsnapshot manifestが変化しました")
	}
	for i, path := range snapshotPaths {
		var snapshot TargetRecoverySnapshot
		if err := readJSONFile(path, &snapshot); err != nil {
			return err
		}
		entry := plan.Entries[i]
		if entry.Index != i+1 || entry.OldPersistentID != snapshot.Target.PersistentID || entry.SourcePath != snapshot.SourcePath || entry.SourceSHA256 != snapshot.SourceSHA256 {
			return fmt.Errorf("承認済み計画とsnapshotが一致しません: index=%d", i+1)
		}
		hash, err := sha256File(entry.SourcePath)
		if err != nil || hash != entry.SourceSHA256 {
			return fmt.Errorf("復元元SHA-256が変化しました: %s", entry.SourcePath)
		}
		if err := verifyAudioDecode(ctx, entry.SourcePath); err != nil {
			return err
		}
	}
	return nil
}

const inspectPersistentIDCountsScript = `function run(argv) {
  const all = Application("Music").libraryPlaylists[0].tracks.persistentID();
  const wanted = {};
  for (let i = 0; i < argv.length; i++) wanted[argv[i]] = 0;
  for (let i = 0; i < all.length; i++) if (Object.prototype.hasOwnProperty.call(wanted, all[i])) wanted[all[i]]++;
  return JSON.stringify(wanted);
}`

func verifyAllPersistentIDsAbsent(ctx context.Context, entries []StageRestoreBatchPlanEntry) error {
	args := []string{"-l", "JavaScript", "-e", inspectPersistentIDCountsScript}
	for _, entry := range entries {
		args = append(args, entry.OldPersistentID)
	}
	cmd := exec.CommandContext(ctx, "osascript", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("旧ID一括確認に失敗しました: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	var counts map[string]int
	if err := json.Unmarshal(stdout.Bytes(), &counts); err != nil {
		return err
	}
	for _, entry := range entries {
		if counts[entry.OldPersistentID] != 0 {
			return fmt.Errorf("旧IDがMusicに残っています。追加を開始しません: %s count=%d", entry.OldPersistentID, counts[entry.OldPersistentID])
		}
	}
	return nil
}
