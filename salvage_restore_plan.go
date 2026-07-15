package main

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type SalvageRestorePlanConfig struct {
	ValidationJSON    string
	TagResultJSON     string
	ManifestJSON      string
	RecoveryPlanJSON  string
	ArtworkResultJSON string
	OutputDir         string
}

type SalvageRestorePlan struct {
	SchemaVersion       int                       `json:"schema_version"`
	CreatedAt           time.Time                 `json:"created_at"`
	ReadOnly            bool                      `json:"read_only"`
	ValidationJSON      string                    `json:"validation_json"`
	ValidationSHA256    string                    `json:"validation_sha256"`
	TagResultJSON       string                    `json:"tag_result_json"`
	TagResultSHA256     string                    `json:"tag_result_sha256"`
	ManifestJSON        string                    `json:"manifest_json"`
	ManifestSHA256      string                    `json:"manifest_sha256"`
	RecoveryPlanJSON    string                    `json:"recovery_plan_json"`
	RecoveryPlanSHA256  string                    `json:"recovery_plan_sha256"`
	ArtworkResultJSON   string                    `json:"artwork_result_json,omitempty"`
	ArtworkResultSHA256 string                    `json:"artwork_result_sha256,omitempty"`
	Counts              map[string]int            `json:"counts"`
	Items               []SalvageRestorePlanItem  `json:"items"`
	Unrestorable        []SalvageUnrestorableItem `json:"unrestorable"`
	AffectedPlaylists   []SalvageAffectedPlaylist `json:"affected_playlists"`
	SafetyChecks        []string                  `json:"safety_checks"`
}

type SalvageRestorePlanItem struct {
	Index                    int                     `json:"index"`
	HistoricalPersistentID   string                  `json:"historical_persistent_id"`
	CurrentCloudPersistentID string                  `json:"current_cloud_persistent_id"`
	Name                     string                  `json:"name"`
	Action                   string                  `json:"action"`
	Metadata                 SalvageOriginalMetadata `json:"metadata"`
	RawSourcePath            string                  `json:"raw_source_path"`
	RawSourceSHA256          string                  `json:"raw_source_sha256"`
	TaggedSourcePath         string                  `json:"tagged_source_path"`
	TaggedSourceSHA256       string                  `json:"tagged_source_sha256"`
	EncodedAudioSHA256       string                  `json:"encoded_audio_sha256"`
	PlaylistMembership       []PlaylistMembership    `json:"playlist_membership,omitempty"`
	ArtworkFiles             []SalvageArtworkFile    `json:"artwork_files,omitempty"`
}

type SalvageUnrestorableItem struct {
	PersistentID string `json:"persistent_id"`
	Name         string `json:"name"`
	Action       string `json:"action"`
	Status       string `json:"status"`
	Reason       string `json:"reason,omitempty"`
}

type SalvageAffectedPlaylist struct {
	PersistentID string `json:"persistent_id"`
	Name         string `json:"name"`
	Tracks       int    `json:"tracks"`
	Occurrences  int    `json:"occurrences"`
}

func RunSalvageRestorePlan(_ context.Context, cfg SalvageRestorePlanConfig) error {
	validationPath, err := canonicalExistingFile(cfg.ValidationJSON)
	if err != nil {
		return fmt.Errorf("validation: %w", err)
	}
	tagResultPath, err := canonicalExistingFile(cfg.TagResultJSON)
	if err != nil {
		return fmt.Errorf("tag-result: %w", err)
	}
	manifestPath, err := canonicalExistingFile(cfg.ManifestJSON)
	if err != nil {
		return fmt.Errorf("manifest: %w", err)
	}
	recoveryPath, err := canonicalExistingFile(cfg.RecoveryPlanJSON)
	if err != nil {
		return fmt.Errorf("recovery-plan: %w", err)
	}
	output, err := canonicalFuturePath(cfg.OutputDir)
	if err != nil {
		return err
	}
	if _, err := os.Stat(output); err == nil {
		return fmt.Errorf("出力先が既に存在します。上書きしません: %s", output)
	} else if !os.IsNotExist(err) {
		return err
	}

	var validation SalvageValidationReport
	if err := readJSONFile(validationPath, &validation); err != nil {
		return err
	}
	if validation.SchemaVersion != 1 || !validation.ReadOnly || len(validation.Items) != 188 {
		return errors.New("188曲の最終salvage-validation.jsonではありません")
	}
	var tags SalvageTagResult
	if err := readJSONFile(tagResultPath, &tags); err != nil {
		return err
	}
	if tags.SchemaVersion != 1 || !tags.Execute || tags.Counts["error"] != 0 {
		return errors.New("完全成功したtag-result.jsonではありません")
	}
	var manifest salvageManifest
	if err := readJSONFile(manifestPath, &manifest); err != nil {
		return err
	}
	if manifest.SchemaVersion != 1 || manifest.SelectionID != salvageSelectionID {
		return errors.New("188曲のsalvage-manifest.jsonではありません")
	}
	var recovery RecoveryPlan
	if err := readJSONFile(recoveryPath, &recovery); err != nil {
		return err
	}
	recoveryTracks, err := selectSalvageTracks(recovery.Tracks)
	if err != nil {
		return err
	}
	recoveryByPID := make(map[string]RecoveryPlanTrack, len(recoveryTracks))
	for _, item := range recoveryTracks {
		recoveryByPID[item.PersistentID] = item
	}
	tagsByPID := make(map[string]SalvageTagResultItem, len(tags.Items))
	for _, item := range tags.Items {
		if _, exists := tagsByPID[item.PersistentID]; exists {
			return fmt.Errorf("tag-resultでPersistent IDが重複しています: %s", item.PersistentID)
		}
		tagsByPID[item.PersistentID] = item
	}
	artworkByPID := make(map[string][]SalvageArtworkFile)
	artworkPath := ""
	artworkHash := ""
	if strings.TrimSpace(cfg.ArtworkResultJSON) != "" {
		artworkPath, err = canonicalExistingFile(cfg.ArtworkResultJSON)
		if err != nil {
			return fmt.Errorf("artwork-result: %w", err)
		}
		var artwork SalvageArtworkResult
		if err := readJSONFile(artworkPath, &artwork); err != nil {
			return err
		}
		if artwork.SchemaVersion != 1 || !artwork.Execute {
			return errors.New("実行済みartwork-result.jsonではありません")
		}
		for _, item := range artwork.Items {
			if item.Status == "exported" {
				artworkByPID[item.PersistentID] = append([]SalvageArtworkFile(nil), item.Files...)
			}
		}
		artworkHash, err = sha256File(artworkPath)
		if err != nil {
			return err
		}
	}

	plan := SalvageRestorePlan{
		SchemaVersion: 1, CreatedAt: time.Now(), ReadOnly: true,
		ValidationJSON: validationPath, TagResultJSON: tagResultPath,
		ManifestJSON: manifestPath, RecoveryPlanJSON: recoveryPath,
		ArtworkResultJSON: artworkPath, ArtworkResultSHA256: artworkHash,
		Counts: make(map[string]int),
		SafetyChecks: []string{
			"救出原本SHA-256と全編デコードを検証済み",
			"タグ付きコピーはAAC音声パケットSHA-256が救出原本と同一",
			"タグ付きコピーの説明タグと監査XMLが完全一致",
			"現在クラウドPersistent IDは取得時の完全メタデータ一致で解決",
			"この計画作成はMusic・音源・プレイリストを変更しない",
		},
	}
	for _, pair := range []struct {
		path   string
		target *string
	}{
		{validationPath, &plan.ValidationSHA256}, {tagResultPath, &plan.TagResultSHA256},
		{manifestPath, &plan.ManifestSHA256}, {recoveryPath, &plan.RecoveryPlanSHA256},
	} {
		*pair.target, err = sha256File(pair.path)
		if err != nil {
			return err
		}
	}
	seenCurrentIDs := make(map[string]string)
	seenTaggedPaths := make(map[string]string)
	for _, validationItem := range validation.Items {
		recoveryItem, ok := recoveryByPID[validationItem.PersistentID]
		if !ok {
			return fmt.Errorf("検証曲が元復旧計画にありません: %s", validationItem.PersistentID)
		}
		if validationItem.Status != "validated_audio" {
			plan.Unrestorable = append(plan.Unrestorable, SalvageUnrestorableItem{
				PersistentID: validationItem.PersistentID, Name: validationItem.Name,
				Action: validationItem.Action, Status: validationItem.Status, Reason: validationItem.Reason,
			})
			plan.Counts[validationItem.Status]++
			continue
		}
		tagItem, ok := tagsByPID[validationItem.PersistentID]
		if !ok || tagItem.Status != "tagged_and_verified" || !tagItem.DecodeChecked || !tagItem.TagsChecked {
			return fmt.Errorf("正常救出曲に完全検証済みタグ付きコピーがありません: %s", validationItem.PersistentID)
		}
		manifestItem := manifest.Tracks[validationItem.PersistentID]
		currentPID := manifestItem.ResolvedPersistentID
		if currentPID != validationItem.ResolvedPersistentID {
			return fmt.Errorf("現在クラウドPersistent IDがmanifestと検証で一致しません: %s", validationItem.PersistentID)
		}
		if currentPID != "" {
			if other, exists := seenCurrentIDs[currentPID]; exists {
				return fmt.Errorf("現在クラウドPersistent IDが救出曲間で重複しています: %s / %s -> %s", other, validationItem.PersistentID, currentPID)
			}
			seenCurrentIDs[currentPID] = validationItem.PersistentID
		}
		if other, exists := seenTaggedPaths[tagItem.DestinationPath]; exists {
			return fmt.Errorf("タグ付き復元元が救出曲間で重複しています: %s / %s", other, validationItem.PersistentID)
		}
		seenTaggedPaths[tagItem.DestinationPath] = validationItem.PersistentID
		if err := verifySalvageRestoreSource(validationItem, tagItem); err != nil {
			return fmt.Errorf("%s: %w", validationItem.PersistentID, err)
		}
		plan.Items = append(plan.Items, SalvageRestorePlanItem{
			HistoricalPersistentID: validationItem.PersistentID, CurrentCloudPersistentID: currentPID,
			Name: validationItem.Name, Action: validationItem.Action, Metadata: validationItem.OriginalMetadata,
			RawSourcePath: validationItem.Path, RawSourceSHA256: validationItem.SHA256,
			TaggedSourcePath: tagItem.DestinationPath, TaggedSourceSHA256: tagItem.DestinationSHA256,
			EncodedAudioSHA256: tagItem.EncodedAudioSHA256,
			PlaylistMembership: append([]PlaylistMembership(nil), recoveryItem.PlaylistMembership...),
			ArtworkFiles:       append([]SalvageArtworkFile(nil), artworkByPID[validationItem.PersistentID]...),
		})
		plan.Counts["restorable"]++
	}
	for index := range plan.Items {
		plan.Items[index].Index = index + 1
	}
	plan.AffectedPlaylists = summarizeSalvagePlaylists(plan.Items)
	plan.Counts["unrestorable"] = len(plan.Unrestorable)
	if len(plan.Items)+len(plan.Unrestorable) != 188 {
		return errors.New("復元可能・不可能の合計が188曲ではありません")
	}
	if err := os.MkdirAll(output, 0o755); err != nil {
		return err
	}
	if err := writeJSONAtomic(filepath.Join(output, "salvage-restore-plan.json"), plan); err != nil {
		return err
	}
	if err := writeSalvageRestorePlanCSV(filepath.Join(output, "salvage-final-list.csv"), plan); err != nil {
		return err
	}
	fmt.Println("=== 一時ファイル救出・読み取り専用復元計画 ===")
	fmt.Printf("復元可能=%d 復元不可能=%d 影響プレイリスト=%d\n", len(plan.Items), len(plan.Unrestorable), len(plan.AffectedPlaylists))
	fmt.Println("Music・音源・プレイリスト変更: 0件")
	fmt.Printf("最終一覧: %s\n", filepath.Join(output, "salvage-final-list.csv"))
	fmt.Printf("計画: %s\n", filepath.Join(output, "salvage-restore-plan.json"))
	return nil
}

func verifySalvageRestoreSource(validation SalvageValidationItem, tags SalvageTagResultItem) error {
	if tags.SourcePath != validation.Path || tags.SourceSHA256 != validation.SHA256 {
		return errors.New("tag-resultの救出原本がvalidationと一致しません")
	}
	for _, pair := range []struct{ path, expected string }{
		{validation.Path, validation.SHA256}, {tags.DestinationPath, tags.DestinationSHA256},
	} {
		hash, err := sha256File(pair.path)
		if err != nil {
			return err
		}
		if !strings.EqualFold(hash, pair.expected) {
			return fmt.Errorf("SHA-256不一致: %s", pair.path)
		}
	}
	return nil
}

func summarizeSalvagePlaylists(items []SalvageRestorePlanItem) []SalvageAffectedPlaylist {
	type accumulator struct {
		name        string
		tracks      map[string]struct{}
		occurrences int
	}
	byID := make(map[string]*accumulator)
	for _, item := range items {
		for _, membership := range item.PlaylistMembership {
			value := byID[membership.PlaylistPersistentID]
			if value == nil {
				value = &accumulator{name: membership.PlaylistName, tracks: make(map[string]struct{})}
				byID[membership.PlaylistPersistentID] = value
			}
			value.tracks[item.HistoricalPersistentID] = struct{}{}
			value.occurrences++
		}
	}
	result := make([]SalvageAffectedPlaylist, 0, len(byID))
	for id, value := range byID {
		result = append(result, SalvageAffectedPlaylist{PersistentID: id, Name: value.name, Tracks: len(value.tracks), Occurrences: value.occurrences})
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Tracks != result[j].Tracks {
			return result[i].Tracks > result[j].Tracks
		}
		return result[i].Name < result[j].Name
	})
	return result
}

func writeSalvageRestorePlanCSV(path string, plan SalvageRestorePlan) error {
	return writeCSVAtomic(path, func(writer *csv.Writer) error {
		if err := writer.Write([]string{"status", "historical_persistent_id", "current_cloud_persistent_id", "action", "name", "artist", "album", "tagged_source_path", "tagged_source_sha256", "playlist_occurrences", "reason"}); err != nil {
			return err
		}
		for _, item := range plan.Items {
			if err := writer.Write([]string{"restorable", item.HistoricalPersistentID, item.CurrentCloudPersistentID, item.Action, item.Name, item.Metadata.Artist, item.Metadata.Album, item.TaggedSourcePath, item.TaggedSourceSHA256, strconv.Itoa(len(item.PlaylistMembership)), ""}); err != nil {
				return err
			}
		}
		for _, item := range plan.Unrestorable {
			if err := writer.Write([]string{item.Status, item.PersistentID, "", item.Action, item.Name, "", "", "", "", "0", item.Reason}); err != nil {
				return err
			}
		}
		return nil
	})
}
