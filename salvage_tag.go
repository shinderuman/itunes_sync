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
	"strconv"
	"strings"
	"time"
)

type SalvageTagConfig struct {
	ValidationJSON string
	OutputDir      string
	Execute        bool
}

type SalvageTagResult struct {
	SchemaVersion  int                    `json:"schema_version"`
	StartedAt      time.Time              `json:"started_at"`
	FinishedAt     time.Time              `json:"finished_at,omitempty"`
	Execute        bool                   `json:"execute"`
	ValidationJSON string                 `json:"validation_json"`
	OutputDir      string                 `json:"output_dir"`
	Counts         map[string]int         `json:"counts"`
	Items          []SalvageTagResultItem `json:"items"`
}

type SalvageTagResultItem struct {
	PersistentID       string `json:"persistent_id"`
	Name               string `json:"name"`
	SourcePath         string `json:"source_path"`
	SourceSHA256       string `json:"source_sha256"`
	DestinationPath    string `json:"destination_path"`
	DestinationSHA256  string `json:"destination_sha256,omitempty"`
	EncodedAudioSHA256 string `json:"encoded_audio_sha256,omitempty"`
	Status             string `json:"status"`
	Error              string `json:"error,omitempty"`
	DecodeChecked      bool   `json:"decode_checked"`
	TagsChecked        bool   `json:"tags_checked"`
}

func RunSalvageTagCopies(ctx context.Context, cfg SalvageTagConfig) error {
	validationPath, err := canonicalExistingFile(cfg.ValidationJSON)
	if err != nil {
		return fmt.Errorf("validation: %w", err)
	}
	var validation SalvageValidationReport
	if err := readJSONFile(validationPath, &validation); err != nil {
		return err
	}
	if validation.SchemaVersion != 1 || !validation.ReadOnly || len(validation.Items) != 188 {
		return errors.New("未対応または188曲の読み取り専用検証でないsalvage-validation.jsonです")
	}
	var selected []SalvageValidationItem
	for _, item := range validation.Items {
		if item.Status == "validated_audio" {
			selected = append(selected, item)
		}
	}
	result := SalvageTagResult{
		SchemaVersion: 1, StartedAt: time.Now(), Execute: cfg.Execute,
		ValidationJSON: validationPath, OutputDir: cfg.OutputDir, Counts: make(map[string]int),
	}
	if !cfg.Execute {
		fmt.Printf("DRY-RUN: 正常救出音源%d件のタグ付きコピーを生成可能です。原本変更0件。--executeで実行します。\n", len(selected))
		return nil
	}
	output, err := filepath.Abs(cfg.OutputDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(output, 0o755); err != nil {
		return err
	}
	result.OutputDir = output
	for index, item := range selected {
		entry := SalvageTagResultItem{
			PersistentID: item.PersistentID, Name: item.Name, SourcePath: item.Path,
			SourceSHA256: item.SHA256, DestinationPath: filepath.Join(output, salvageTaggedFilename(item)),
		}
		fmt.Printf("[%d/%d] %s\n", index+1, len(selected), item.Name)
		if err := createTaggedSalvageCopy(ctx, item, &entry); err != nil {
			entry.Status = "error"
			entry.Error = err.Error()
			result.Counts[entry.Status]++
			result.Items = append(result.Items, entry)
			continue
		}
		entry.Status = "tagged_and_verified"
		result.Counts[entry.Status]++
		result.Items = append(result.Items, entry)
	}
	result.FinishedAt = time.Now()
	if err := writeJSONAtomic(filepath.Join(output, "tag-result.json"), result); err != nil {
		return err
	}
	if result.Counts["error"] != 0 {
		return fmt.Errorf("タグ付きコピー%d件でエラー。原本は変更していません", result.Counts["error"])
	}
	fmt.Printf("完了: タグ付き・音声同一・全編デコード検証済み=%d\n", result.Counts["tagged_and_verified"])
	fmt.Printf("結果: %s\n", filepath.Join(output, "tag-result.json"))
	return nil
}

func salvageTaggedFilename(item SalvageValidationItem) string {
	name := strings.NewReplacer(
		"/", "_", "\\", "_", ":", "_", "\x00", "_",
		"\n", "_", "\r", "_", "\t", "_",
	).Replace(strings.TrimSpace(item.Name))
	if name == "" {
		name = "untitled"
	}
	nameRunes := []rune(name)
	if len(nameRunes) > 160 {
		name = string(nameRunes[:160])
	}
	return item.PersistentID + " - " + name + ".m4a"
}

func createTaggedSalvageCopy(ctx context.Context, item SalvageValidationItem, result *SalvageTagResultItem) error {
	if item.Path == "" || item.SHA256 == "" || !item.DecodeChecked {
		return errors.New("入力が正常音源として完全検証されていません")
	}
	currentHash, err := sha256File(item.Path)
	if err != nil {
		return err
	}
	if !strings.EqualFold(currentHash, item.SHA256) {
		return errors.New("検証後に救出原本のSHA-256が変わっています")
	}
	if info, err := os.Lstat(result.DestinationPath); err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("出力先が通常ファイルではありません: %s", result.DestinationPath)
		}
		return verifyExistingTaggedSalvageCopy(ctx, item, result)
	} else if !os.IsNotExist(err) {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(result.DestinationPath), ".salvage-tag-*.m4a")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	if err := temporary.Close(); err != nil {
		_ = os.Remove(temporaryPath)
		return err
	}
	_ = os.Remove(temporaryPath)
	defer os.Remove(temporaryPath)
	args := []string{"-nostdin", "-v", "error", "-i", item.Path, "-map", "0:a:0", "-map_metadata", "0", "-c", "copy", "-movflags", "use_metadata_tags"}
	for key, value := range salvageFFmpegMetadata(item.OriginalMetadata) {
		args = append(args, "-metadata", key+"="+value)
	}
	args = append(args, temporaryPath)
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		return errors.New("ffmpegが見つかりません")
	}
	cmd := exec.CommandContext(ctx, ffmpeg, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("タグ付きstream copy失敗: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	if err := verifyAudioDecode(ctx, temporaryPath); err != nil {
		return fmt.Errorf("タグ付与後の全編デコード失敗: %w", err)
	}
	result.DecodeChecked = true
	sourceAudioHash, err := encodedAudioHash(ctx, item.Path)
	if err != nil {
		return err
	}
	destinationAudioHash, err := encodedAudioHash(ctx, temporaryPath)
	if err != nil {
		return err
	}
	if sourceAudioHash != destinationAudioHash {
		return errors.New("タグ付与前後でエンコード済み音声パケットSHA-256が変わりました")
	}
	result.EncodedAudioSHA256 = sourceAudioHash
	if err := verifySalvageTags(ctx, item.Path, temporaryPath, item.OriginalMetadata); err != nil {
		return err
	}
	result.TagsChecked = true
	result.DestinationSHA256, err = sha256File(temporaryPath)
	if err != nil {
		return err
	}
	if err := os.Rename(temporaryPath, result.DestinationPath); err != nil {
		return err
	}
	return nil
}

func verifyExistingTaggedSalvageCopy(ctx context.Context, item SalvageValidationItem, result *SalvageTagResultItem) error {
	if err := verifyAudioDecode(ctx, result.DestinationPath); err != nil {
		return fmt.Errorf("既存タグ付きコピーの全編デコード失敗: %w", err)
	}
	result.DecodeChecked = true
	sourceAudioHash, err := encodedAudioHash(ctx, item.Path)
	if err != nil {
		return err
	}
	destinationAudioHash, err := encodedAudioHash(ctx, result.DestinationPath)
	if err != nil {
		return err
	}
	if sourceAudioHash != destinationAudioHash {
		return errors.New("既存タグ付きコピーの音声が救出原本と一致しません。上書きしません")
	}
	result.EncodedAudioSHA256 = sourceAudioHash
	if err := verifySalvageTags(ctx, item.Path, result.DestinationPath, item.OriginalMetadata); err != nil {
		return fmt.Errorf("既存タグ付きコピー: %w", err)
	}
	result.TagsChecked = true
	result.DestinationSHA256, err = sha256File(result.DestinationPath)
	return err
}

func salvageFFmpegMetadata(metadata SalvageOriginalMetadata) map[string]string {
	result := map[string]string{
		"title": metadata.Name, "artist": metadata.Artist, "album_artist": metadata.AlbumArtist,
		"composer": metadata.Composer, "comment": metadata.Comment, "album": metadata.Album,
		"genre": metadata.Genre, "sort_album": metadata.SortAlbum,
	}
	if metadata.Year > 0 {
		result["date"] = strconv.Itoa(metadata.Year)
	}
	if metadata.TrackNumber > 0 {
		result["track"] = fractionTag(metadata.TrackNumber, metadata.TrackCount)
	}
	if metadata.DiscNumber > 0 {
		result["disc"] = fractionTag(metadata.DiscNumber, metadata.DiscCount)
	}
	if metadata.Compilation {
		result["compilation"] = "1"
	}
	for key, value := range result {
		if value == "" {
			delete(result, key)
		}
	}
	return result
}

func fractionTag(number, count int) string {
	if count > 0 {
		return fmt.Sprintf("%d/%d", number, count)
	}
	return strconv.Itoa(number)
}

func encodedAudioHash(ctx context.Context, path string) (string, error) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		return "", errors.New("ffmpegが見つかりません")
	}
	cmd := exec.CommandContext(ctx, ffmpeg, "-nostdin", "-v", "error", "-i", path, "-map", "0:a:0", "-c", "copy", "-f", "hash", "-hash", "sha256", "-")
	output, err := cmd.Output()
	if err != nil {
		return "", err
	}
	value := strings.TrimSpace(string(output))
	if !strings.HasPrefix(value, "SHA256=") || len(value) != len("SHA256=")+64 {
		return "", fmt.Errorf("音声パケットSHA-256を取得できません: %q", value)
	}
	return strings.TrimPrefix(value, "SHA256="), nil
}

func verifySalvageTags(ctx context.Context, sourcePath, destinationPath string, expected SalvageOriginalMetadata) error {
	sourceTags, err := readSalvageTags(ctx, sourcePath)
	if err != nil {
		return err
	}
	destinationTags, err := readSalvageTags(ctx, destinationPath)
	if err != nil {
		return err
	}
	for key, expectedValue := range salvageFFmpegMetadata(expected) {
		if destinationTags[key] != expectedValue {
			return fmt.Errorf("タグ不一致 %s: got=%q expected=%q", key, destinationTags[key], expectedValue)
		}
	}
	for _, key := range []string{"iTunNORM", "iTunSMPB", "Encoding Params", "creation_time"} {
		if sourceTags[key] != "" && destinationTags[key] != sourceTags[key] {
			return fmt.Errorf("元音声の技術タグ%sが保持されませんでした: got=%q expected=%q", key, destinationTags[key], sourceTags[key])
		}
	}
	return nil
}

func readSalvageTags(ctx context.Context, path string) (map[string]string, error) {
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		return nil, errors.New("ffprobeが見つかりません")
	}
	cmd := exec.CommandContext(ctx, ffprobe, "-v", "error", "-show_entries", "format_tags", "-of", "json", path)
	output, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Format struct {
			Tags map[string]string `json:"tags"`
		} `json:"format"`
	}
	if err := json.Unmarshal(output, &parsed); err != nil {
		return nil, err
	}
	return parsed.Format.Tags, nil
}
