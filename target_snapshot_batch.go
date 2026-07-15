package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"time"
)

type TargetSnapshotBatchConfig struct {
	RecoveryPlanJSON string
	OutputDir        string
}

type TargetSnapshotBatchEntry struct {
	Index          int       `json:"index"`
	PersistentID   string    `json:"persistent_id"`
	Name           string    `json:"name"`
	OutputDir      string    `json:"output_dir"`
	SnapshotJSON   string    `json:"snapshot_json"`
	SnapshotSHA256 string    `json:"snapshot_sha256,omitempty"`
	Completed      bool      `json:"completed"`
	CompletedAt    time.Time `json:"completed_at,omitempty"`
}

type TargetSnapshotBatchManifest struct {
	SchemaVersion      int                        `json:"schema_version"`
	CreatedAt          time.Time                  `json:"created_at"`
	UpdatedAt          time.Time                  `json:"updated_at"`
	ReadOnly           bool                       `json:"read_only"`
	RecoveryPlanJSON   string                     `json:"recovery_plan_json"`
	RecoveryPlanSHA256 string                     `json:"recovery_plan_sha256"`
	Action             string                     `json:"action"`
	Total              int                        `json:"total"`
	Completed          int                        `json:"completed"`
	Entries            []TargetSnapshotBatchEntry `json:"entries"`
}

func RunTargetSnapshotBatch(ctx context.Context, cfg TargetSnapshotBatchConfig) error {
	planPath, err := canonicalExistingFile(cfg.RecoveryPlanJSON)
	if err != nil {
		return fmt.Errorf("plan: %w", err)
	}
	var plan RecoveryPlan
	if err := readJSONFile(planPath, &plan); err != nil {
		return err
	}
	if !plan.ReadOnly {
		return errors.New("読み取り専用のrecovery-plan.jsonではありません")
	}
	planHash, err := sha256File(planPath)
	if err != nil {
		return err
	}
	output, err := canonicalFuturePath(cfg.OutputDir)
	if err != nil {
		return err
	}
	manifestPath := filepath.Join(output, "manifest.json")
	expected := TargetSnapshotBatchManifest{
		SchemaVersion: 1, CreatedAt: time.Now(), UpdatedAt: time.Now(), ReadOnly: true,
		RecoveryPlanJSON: planPath, RecoveryPlanSHA256: planHash, Action: "restore_uploaded_from_local",
	}
	for _, target := range plan.Tracks {
		if target.Action != expected.Action {
			continue
		}
		index := len(expected.Entries) + 1
		dir := filepath.Join(output, fmt.Sprintf("target-%03d-%s", index, target.PersistentID))
		expected.Entries = append(expected.Entries, TargetSnapshotBatchEntry{
			Index: index, PersistentID: target.PersistentID, Name: target.Name,
			OutputDir: dir, SnapshotJSON: filepath.Join(dir, "target-snapshot.json"),
		})
	}
	expected.Total = len(expected.Entries)
	if expected.Total == 0 {
		return errors.New("restore_uploaded_from_local対象が0件です")
	}

	manifest := expected
	if _, statErr := os.Stat(manifestPath); statErr == nil {
		if err := readJSONFile(manifestPath, &manifest); err != nil {
			return err
		}
		if !sameTargetSnapshotBatchDefinition(manifest, expected) {
			return errors.New("既存manifestと現在の復旧計画または対象一覧が一致しません")
		}
	} else if !os.IsNotExist(statErr) {
		return statErr
	} else {
		if err := os.MkdirAll(output, 0o755); err != nil {
			return err
		}
		if err := writeJSONAtomic(manifestPath, manifest); err != nil {
			return err
		}
	}

	for i := range manifest.Entries {
		entry := &manifest.Entries[i]
		if entry.Completed {
			if err := verifyBatchSnapshotEntry(*entry, manifest); err != nil {
				return fmt.Errorf("完了済みスナップショット検証: %w", err)
			}
			continue
		}
		if _, err := os.Stat(entry.OutputDir); err == nil {
			return fmt.Errorf("未完了対象の出力先が既に存在します。上書きしません: %s", entry.OutputDir)
		} else if !os.IsNotExist(err) {
			return err
		}
		fmt.Printf("\n=== 一括スナップショット %d/%d ===\n", entry.Index, manifest.Total)
		if err := RunTargetSnapshot(ctx, TargetSnapshotConfig{
			RecoveryPlanJSON: planPath, PersistentID: entry.PersistentID, OutputDir: entry.OutputDir,
		}); err != nil {
			return err
		}
		hash, err := sha256File(entry.SnapshotJSON)
		if err != nil {
			return err
		}
		entry.SnapshotSHA256 = hash
		entry.Completed = true
		entry.CompletedAt = time.Now()
		manifest.Completed++
		manifest.UpdatedAt = time.Now()
		if err := writeJSONAtomic(manifestPath, manifest); err != nil {
			return err
		}
	}
	fmt.Printf("一括スナップショット完了: %d/%d\n", manifest.Completed, manifest.Total)
	fmt.Printf("manifest: %s\n", manifestPath)
	return nil
}

func sameTargetSnapshotBatchDefinition(actual, expected TargetSnapshotBatchManifest) bool {
	if actual.SchemaVersion != expected.SchemaVersion || !actual.ReadOnly || actual.RecoveryPlanJSON != expected.RecoveryPlanJSON || actual.RecoveryPlanSHA256 != expected.RecoveryPlanSHA256 || actual.Action != expected.Action || actual.Total != expected.Total || len(actual.Entries) != len(expected.Entries) {
		return false
	}
	for i := range actual.Entries {
		a, b := actual.Entries[i], expected.Entries[i]
		a.SnapshotSHA256, b.SnapshotSHA256 = "", ""
		a.Completed, b.Completed = false, false
		a.CompletedAt, b.CompletedAt = time.Time{}, time.Time{}
		if !reflect.DeepEqual(a, b) {
			return false
		}
	}
	return true
}

func verifyBatchSnapshotEntry(entry TargetSnapshotBatchEntry, manifest TargetSnapshotBatchManifest) error {
	if !entry.Completed || entry.SnapshotSHA256 == "" {
		return fmt.Errorf("未完了です: %s", entry.PersistentID)
	}
	hash, err := sha256File(entry.SnapshotJSON)
	if err != nil {
		return err
	}
	if hash != entry.SnapshotSHA256 {
		return fmt.Errorf("snapshot SHA-256不一致: %s", entry.PersistentID)
	}
	var snapshot TargetRecoverySnapshot
	if err := readJSONFile(entry.SnapshotJSON, &snapshot); err != nil {
		return err
	}
	if snapshot.SchemaVersion != 1 || !snapshot.ReadOnly || !snapshot.SourceDecodeChecked || snapshot.RecoveryPlanSHA256 != manifest.RecoveryPlanSHA256 || snapshot.Target.PersistentID != entry.PersistentID {
		return fmt.Errorf("snapshot内容がmanifestと一致しません: %s", entry.PersistentID)
	}
	return nil
}

func resolveSnapshotPaths(csv, manifestPath string) ([]string, error) {
	if manifestPath == "" {
		return parseSnapshotPaths(csv)
	}
	path, err := canonicalExistingFile(manifestPath)
	if err != nil {
		return nil, err
	}
	var manifest TargetSnapshotBatchManifest
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	decodeErr := json.NewDecoder(file).Decode(&manifest)
	closeErr := file.Close()
	if decodeErr != nil {
		return nil, decodeErr
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if manifest.SchemaVersion != 1 || !manifest.ReadOnly || manifest.Completed != manifest.Total || manifest.Total < 2 {
		return nil, errors.New("完了済みの一括スナップショットmanifestではありません")
	}
	paths := make([]string, 0, manifest.Total)
	for _, entry := range manifest.Entries {
		if err := verifyBatchSnapshotEntry(entry, manifest); err != nil {
			return nil, err
		}
		paths = append(paths, entry.SnapshotJSON)
	}
	return paths, nil
}
