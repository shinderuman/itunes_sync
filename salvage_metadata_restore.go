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
	"strconv"
	"strings"
	"time"
)

type SalvageMetadataRestoreConfig struct {
	ValidationJSON  string
	TagResultJSON   string
	StageResultJSON string
	OutputDir       string
	Execute         bool
}

type SalvageMetadataRestorePlanEntry struct {
	Index                int                     `json:"index"`
	OldPersistentID      string                  `json:"old_persistent_id"`
	NewPersistentID      string                  `json:"new_persistent_id"`
	OriginalPersistentID string                  `json:"original_persistent_id"`
	SourcePath           string                  `json:"source_path"`
	EncodedAudioSHA256   string                  `json:"encoded_audio_sha256"`
	Metadata             SalvageOriginalMetadata `json:"metadata"`
}

type SalvageMetadataRestorePlan struct {
	SchemaVersion       int                               `json:"schema_version"`
	CreatedAt           time.Time                         `json:"created_at"`
	ExecuteRequested    bool                              `json:"execute_requested"`
	ValidationJSON      string                            `json:"validation_json"`
	ValidationSHA256    string                            `json:"validation_sha256"`
	TagResultJSON       string                            `json:"tag_result_json"`
	TagResultSHA256     string                            `json:"tag_result_sha256"`
	StageResultJSON     string                            `json:"stage_result_json"`
	StageResultSHA256   string                            `json:"stage_result_sha256"`
	InspectScript       string                            `json:"inspect_script"`
	InspectScriptSHA256 string                            `json:"inspect_script_sha256"`
	RestoreScript       string                            `json:"restore_script"`
	RestoreScriptSHA256 string                            `json:"restore_script_sha256"`
	Entries             []SalvageMetadataRestorePlanEntry `json:"entries"`
	SafetyChecks        []string                          `json:"safety_checks"`
}

type SalvageMetadataRestoreResultEntry struct {
	Index           int       `json:"index"`
	NewPersistentID string    `json:"new_persistent_id"`
	Location        string    `json:"location"`
	AlreadyCorrect  bool      `json:"already_correct"`
	VerifiedAt      time.Time `json:"verified_at"`
}

type SalvageMetadataRestoreResult struct {
	SchemaVersion int                                 `json:"schema_version"`
	StartedAt     time.Time                           `json:"started_at"`
	UpdatedAt     time.Time                           `json:"updated_at"`
	FinishedAt    time.Time                           `json:"finished_at,omitempty"`
	Phase         string                              `json:"phase"`
	Total         int                                 `json:"total"`
	Completed     int                                 `json:"completed"`
	Entries       []SalvageMetadataRestoreResultEntry `json:"entries"`
}

type liveSalvageMetadata struct {
	PersistentID string
	Metadata     SalvageOriginalMetadata
	Location     string
}

func RunSalvageMetadataRestore(ctx context.Context, cfg SalvageMetadataRestoreConfig) error {
	plan, err := buildSalvageMetadataRestorePlan(cfg)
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
	planPath := filepath.Join(output, "metadata-restore-plan.json")
	resultPath := filepath.Join(output, "metadata-restore-result.json")
	if !cfg.Execute {
		if _, err := os.Stat(planPath); err == nil {
			return fmt.Errorf("計画が既に存在します: %s", planPath)
		} else if !os.IsNotExist(err) {
			return err
		}
		if err := writeJSONAtomic(planPath, plan); err != nil {
			return err
		}
		fmt.Printf("救出メタデータ復元ドライラン完了: %d曲、Musicへの変更0件\n", len(plan.Entries))
		return nil
	}
	var approved SalvageMetadataRestorePlan
	if err := readJSONFile(planPath, &approved); err != nil {
		return errors.New("先に同じ入力でドライランを実行してください")
	}
	if !sameSalvageMetadataRestorePlan(approved, *plan) {
		return errors.New("ドライラン後に入力、スクリプト、対象IDまたは復元メタデータが変化しました")
	}

	result := SalvageMetadataRestoreResult{SchemaVersion: 1, StartedAt: time.Now(), UpdatedAt: time.Now(), Phase: "started", Total: len(plan.Entries)}
	if _, err := os.Stat(resultPath); err == nil {
		if err := readJSONFile(resultPath, &result); err != nil {
			return err
		}
		if result.SchemaVersion != 1 || result.Total != len(plan.Entries) || result.Completed != len(result.Entries) {
			return errors.New("既存のメタデータ復元結果が計画と一致しません")
		}
	} else if !os.IsNotExist(err) {
		return err
	} else if err := writeJSONAtomic(resultPath, result); err != nil {
		return err
	}
	completed := make(map[string]bool, len(result.Entries))
	for _, entry := range result.Entries {
		completed[entry.NewPersistentID] = true
	}
	for _, entry := range plan.Entries {
		if completed[entry.NewPersistentID] {
			live, err := inspectSalvageMusicMetadata(ctx, plan.InspectScript, entry.NewPersistentID)
			if err != nil {
				return err
			}
			if err := verifyLiveSalvageMetadata(live, entry); err != nil {
				return fmt.Errorf("完了済み曲の再検証: %w", err)
			}
			continue
		}
		fmt.Printf("[%d/%d] %s\n", entry.Index, len(plan.Entries), entry.Metadata.Name)
		live, err := inspectSalvageMusicMetadata(ctx, plan.InspectScript, entry.NewPersistentID)
		if err != nil {
			return err
		}
		if live.Location == "" {
			return fmt.Errorf("ローカル音源がありません: %s", entry.Metadata.Name)
		}
		location, err := canonicalExistingFile(live.Location)
		if err != nil {
			return err
		}
		audioHash, err := encodedAudioHash(ctx, location)
		if err != nil {
			return err
		}
		if audioHash != entry.EncodedAudioSHA256 {
			return fmt.Errorf("Music上の音声パケットが救出音源と一致しません: %s", entry.Metadata.Name)
		}
		alreadyCorrect := metadataEqual(live.Metadata, entry.Metadata)
		if !alreadyCorrect {
			live, err = restoreSalvageMusicMetadataWithRetry(ctx, plan.InspectScript, plan.RestoreScript, entry, location, 45*time.Second)
			if err != nil {
				return err
			}
		}
		if err := verifyLiveSalvageMetadata(live, entry); err != nil {
			return err
		}
		finalLocation, err := canonicalExistingFile(live.Location)
		if err != nil {
			return err
		}
		finalAudioHash, err := encodedAudioHash(ctx, finalLocation)
		if err != nil {
			return err
		}
		if finalAudioHash != entry.EncodedAudioSHA256 {
			return fmt.Errorf("メタデータ復元後に音声パケットが変化しました: %s", entry.Metadata.Name)
		}
		result.Entries = append(result.Entries, SalvageMetadataRestoreResultEntry{Index: entry.Index, NewPersistentID: entry.NewPersistentID, Location: finalLocation, AlreadyCorrect: alreadyCorrect, VerifiedAt: time.Now()})
		result.Completed = len(result.Entries)
		result.UpdatedAt = time.Now()
		result.Phase = fmt.Sprintf("completed_%d_of_%d", result.Completed, result.Total)
		if err := writeJSONAtomic(resultPath, result); err != nil {
			return err
		}
	}
	result.Phase = "all_metadata_and_audio_verified"
	result.FinishedAt = time.Now()
	result.UpdatedAt = result.FinishedAt
	if err := writeJSONAtomic(resultPath, result); err != nil {
		return err
	}
	fmt.Printf("救出メタデータ復元完了: %d/%d\n", result.Completed, result.Total)
	return nil
}

func buildSalvageMetadataRestorePlan(cfg SalvageMetadataRestoreConfig) (*SalvageMetadataRestorePlan, error) {
	validationPath, err := canonicalExistingFile(cfg.ValidationJSON)
	if err != nil {
		return nil, err
	}
	tagPath, err := canonicalExistingFile(cfg.TagResultJSON)
	if err != nil {
		return nil, err
	}
	stagePath, err := canonicalExistingFile(cfg.StageResultJSON)
	if err != nil {
		return nil, err
	}
	inspectScript, err := canonicalExistingFile(filepath.Join("scripts", "inspect_music_track_metadata.applescript"))
	if err != nil {
		return nil, err
	}
	restoreScript, err := canonicalExistingFile(filepath.Join("scripts", "restore_music_track_metadata.applescript"))
	if err != nil {
		return nil, err
	}
	var validation SalvageValidationReport
	if err := readJSONFile(validationPath, &validation); err != nil {
		return nil, err
	}
	var tags SalvageTagResult
	if err := readJSONFile(tagPath, &tags); err != nil {
		return nil, err
	}
	var stage StageRestoreBatchResult
	if err := readJSONFile(stagePath, &stage); err != nil {
		return nil, err
	}
	if validation.SchemaVersion != 1 || tags.SchemaVersion != 1 || stage.SchemaVersion != 1 || stage.Phase != "all_verified" || stage.Completed != 163 || len(stage.Entries) != 163 {
		return nil, errors.New("163曲の完全検証済み救出・タグ・ステージ結果ではありません")
	}
	validationByPID := make(map[string]SalvageValidationItem)
	for _, item := range validation.Items {
		if item.Status == "validated_audio" {
			validationByPID[item.PersistentID] = item
		}
	}
	tagByDestination := make(map[string]SalvageTagResultItem)
	for _, item := range tags.Items {
		if item.Status == "tagged_and_verified" && item.EncodedAudioSHA256 != "" {
			tagByDestination[filepath.Clean(item.DestinationPath)] = item
		}
	}
	plan := &SalvageMetadataRestorePlan{
		SchemaVersion: 1, CreatedAt: time.Now(), ExecuteRequested: cfg.Execute,
		ValidationJSON: validationPath, TagResultJSON: tagPath, StageResultJSON: stagePath,
		InspectScript: inspectScript, RestoreScript: restoreScript,
		SafetyChecks: []string{"新Persistent IDを完全検証済みstage結果から限定", "Music上の音声パケットSHA-256が救出音源と一致する場合だけ更新", "曲ごとに全メタデータを再読取し音声パケット不変を検証", "各曲の成功結果を再開可能なcheckpointへ保存"},
	}
	for target, destination := range map[*string]string{
		&plan.ValidationSHA256: validationPath, &plan.TagResultSHA256: tagPath, &plan.StageResultSHA256: stagePath,
		&plan.InspectScriptSHA256: inspectScript, &plan.RestoreScriptSHA256: restoreScript,
	} {
		*target, err = sha256File(destination)
		if err != nil {
			return nil, err
		}
	}
	sort.Slice(stage.Entries, func(i, j int) bool { return stage.Entries[i].Index < stage.Entries[j].Index })
	for _, staged := range stage.Entries {
		var restorePlan StageRestorePlan
		if err := readJSONFile(filepath.Join(staged.RunDir, "restore-plan.json"), &restorePlan); err != nil {
			return nil, err
		}
		var restoreResult StageRestoreResult
		if err := readJSONFile(filepath.Join(staged.RunDir, "restore-result.json"), &restoreResult); err != nil {
			return nil, err
		}
		if restorePlan.OldTrack == nil || restorePlan.OldTrack.PersistentID != staged.OldPersistentID || restoreResult.NewPersistentID != staged.NewPersistentID || restoreResult.Phase != "verified" {
			return nil, fmt.Errorf("ステージ個別結果が一致しません: index=%d", staged.Index)
		}
		tagged, ok := tagByDestination[filepath.Clean(restorePlan.SourcePath)]
		if !ok {
			return nil, fmt.Errorf("タグ結果を復元元へ対応付けできません: %s", restorePlan.SourcePath)
		}
		validated, ok := validationByPID[tagged.PersistentID]
		if !ok || validated.OriginalMetadata.Name == "" || validated.OriginalMetadata.Name != restorePlan.OldTrack.Name || validated.OriginalMetadata.Artist != restorePlan.OldTrack.Artist || validated.OriginalMetadata.Album != restorePlan.OldTrack.Album {
			return nil, fmt.Errorf("元メタデータと削除前項目が一致しません: %s", restorePlan.OldTrack.Name)
		}
		plan.Entries = append(plan.Entries, SalvageMetadataRestorePlanEntry{
			Index: staged.Index, OldPersistentID: staged.OldPersistentID, NewPersistentID: staged.NewPersistentID,
			OriginalPersistentID: tagged.PersistentID, SourcePath: restorePlan.SourcePath,
			EncodedAudioSHA256: tagged.EncodedAudioSHA256, Metadata: validated.OriginalMetadata,
		})
	}
	return plan, nil
}

func sameSalvageMetadataRestorePlan(a, b SalvageMetadataRestorePlan) bool {
	a.CreatedAt, b.CreatedAt = time.Time{}, time.Time{}
	a.ExecuteRequested, b.ExecuteRequested = false, false
	return reflect.DeepEqual(a, b)
}

func inspectSalvageMusicMetadata(ctx context.Context, script, persistentID string) (liveSalvageMetadata, error) {
	cmd := exec.CommandContext(ctx, "osascript", script, persistentID)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil {
		return liveSalvageMetadata{}, fmt.Errorf("Musicメタデータ読取: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return parseLiveSalvageMetadata(string(output))
}

func restoreSalvageMusicMetadata(ctx context.Context, script string, entry SalvageMetadataRestorePlanEntry, currentLocation string) (liveSalvageMetadata, error) {
	m := entry.Metadata
	args := []string{script, entry.NewPersistentID, currentLocation, m.Name, m.Artist, m.Album, m.AlbumArtist, m.Composer, m.Comment, m.Genre,
		strconv.Itoa(m.DiscNumber), strconv.Itoa(m.DiscCount), strconv.Itoa(m.TrackNumber), strconv.Itoa(m.TrackCount), strconv.Itoa(m.Year),
		strconv.FormatBool(m.Compilation), strconv.Itoa(m.PlayCount), strconv.Itoa(m.SkipCount), strconv.Itoa(m.Rating), strconv.FormatBool(m.Favorited), m.SortAlbum}
	cmd := exec.CommandContext(ctx, "osascript", args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil {
		return liveSalvageMetadata{}, fmt.Errorf("Musicメタデータ復元: %s: %w: %s", m.Name, err, strings.TrimSpace(stderr.String()))
	}
	return parseLiveSalvageMetadata(string(output))
}

func restoreSalvageMusicMetadataWithRetry(ctx context.Context, inspectScript, restoreScript string, entry SalvageMetadataRestorePlanEntry, currentLocation string, timeout time.Duration) (liveSalvageMetadata, error) {
	deadline := time.Now().Add(timeout)
	var lastErr error
	for {
		live, err := restoreSalvageMusicMetadata(ctx, restoreScript, entry, currentLocation)
		if err == nil {
			return live, nil
		}
		lastErr = err
		inspected, inspectErr := inspectSalvageMusicMetadata(ctx, inspectScript, entry.NewPersistentID)
		if inspectErr == nil {
			if metadataEqual(inspected.Metadata, entry.Metadata) {
				return inspected, nil
			}
			if inspected.Location != "" {
				currentLocation = inspected.Location
			}
		}
		if time.Now().After(deadline) {
			return liveSalvageMetadata{}, lastErr
		}
		timer := time.NewTimer(time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return liveSalvageMetadata{}, ctx.Err()
		case <-timer.C:
		}
	}
}

func parseLiveSalvageMetadata(output string) (liveSalvageMetadata, error) {
	fields := strings.Split(strings.TrimSuffix(strings.TrimSuffix(output, "\n"), "\r"), "\t")
	if len(fields) != 20 {
		return liveSalvageMetadata{}, fmt.Errorf("Musicメタデータ応答列数が不正です: %d", len(fields))
	}
	integer := func(index int) (int, error) { return strconv.Atoi(fields[index]) }
	boolean := func(index int) (bool, error) { return strconv.ParseBool(strings.ToLower(fields[index])) }
	discNumber, err := integer(8)
	if err != nil {
		return liveSalvageMetadata{}, err
	}
	discCount, err := integer(9)
	if err != nil {
		return liveSalvageMetadata{}, err
	}
	trackNumber, err := integer(10)
	if err != nil {
		return liveSalvageMetadata{}, err
	}
	trackCount, err := integer(11)
	if err != nil {
		return liveSalvageMetadata{}, err
	}
	year, err := integer(12)
	if err != nil {
		return liveSalvageMetadata{}, err
	}
	compilation, err := boolean(13)
	if err != nil {
		return liveSalvageMetadata{}, err
	}
	playCount, err := integer(14)
	if err != nil {
		return liveSalvageMetadata{}, err
	}
	skipCount, err := integer(15)
	if err != nil {
		return liveSalvageMetadata{}, err
	}
	rating, err := integer(16)
	if err != nil {
		return liveSalvageMetadata{}, err
	}
	favorited, err := boolean(17)
	if err != nil {
		return liveSalvageMetadata{}, err
	}
	return liveSalvageMetadata{PersistentID: fields[0], Metadata: SalvageOriginalMetadata{
		Name: fields[1], Artist: fields[2], Album: fields[3], AlbumArtist: fields[4], Composer: fields[5], Comment: fields[6], Genre: fields[7],
		DiscNumber: discNumber, DiscCount: discCount, TrackNumber: trackNumber, TrackCount: trackCount, Year: year, Compilation: compilation,
		PlayCount: playCount, SkipCount: skipCount, Rating: rating, Favorited: favorited, SortAlbum: fields[18],
	}, Location: fields[19]}, nil
}

func metadataEqual(live, expected SalvageOriginalMetadata) bool {
	return live.Name == expected.Name && live.Artist == expected.Artist && live.Album == expected.Album && live.AlbumArtist == expected.AlbumArtist &&
		live.Composer == expected.Composer && live.Comment == expected.Comment && live.Genre == expected.Genre && live.DiscNumber == expected.DiscNumber &&
		live.DiscCount == expected.DiscCount && live.TrackNumber == expected.TrackNumber && live.TrackCount == expected.TrackCount && live.Year == expected.Year &&
		live.Compilation == expected.Compilation && live.PlayCount == expected.PlayCount && live.SkipCount == expected.SkipCount && live.Rating == expected.Rating &&
		live.Favorited == expected.Favorited && live.SortAlbum == expected.SortAlbum
}

func verifyLiveSalvageMetadata(live liveSalvageMetadata, entry SalvageMetadataRestorePlanEntry) error {
	if live.PersistentID != entry.NewPersistentID {
		return fmt.Errorf("新Persistent IDが変化しました: %s", entry.Metadata.Name)
	}
	if !metadataEqual(live.Metadata, entry.Metadata) {
		return fmt.Errorf("Music上のメタデータが元データと一致しません: %s", entry.Metadata.Name)
	}
	if live.Location == "" {
		return fmt.Errorf("Music上のローカル場所が空です: %s", entry.Metadata.Name)
	}
	return nil
}
