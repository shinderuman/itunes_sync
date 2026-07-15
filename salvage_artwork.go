package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type SalvageArtworkConfig struct {
	ValidationJSON string
	OutputDir      string
	Execute        bool
}

type SalvageArtworkResult struct {
	SchemaVersion  int                        `json:"schema_version"`
	StartedAt      time.Time                  `json:"started_at"`
	FinishedAt     time.Time                  `json:"finished_at,omitempty"`
	Execute        bool                       `json:"execute"`
	ValidationJSON string                     `json:"validation_json"`
	OutputDir      string                     `json:"output_dir"`
	Counts         map[string]int             `json:"counts"`
	Items          []SalvageArtworkResultItem `json:"items"`
}

type SalvageArtworkResultItem struct {
	PersistentID         string               `json:"persistent_id"`
	ResolvedPersistentID string               `json:"resolved_persistent_id,omitempty"`
	Name                 string               `json:"name"`
	ExpectedArtworkCount int                  `json:"expected_artwork_count"`
	LiveArtworkCount     int                  `json:"live_artwork_count"`
	Status               string               `json:"status"`
	Error                string               `json:"error,omitempty"`
	Files                []SalvageArtworkFile `json:"files,omitempty"`
}

type SalvageArtworkFile struct {
	Path        string `json:"path"`
	Size        int64  `json:"size"`
	SHA256      string `json:"sha256"`
	ContentType string `json:"content_type"`
}

const exportSalvageArtworkScript = `on run argv
  set oldPID to item 1 of argv
  set targetName to item 2 of argv
  set targetArtist to item 3 of argv
  set targetAlbum to item 4 of argv
  set outputPrefix to item 5 of argv
  tell application "Music"
    set matches to every track of library playlist 1 whose persistent ID is oldPID
    if (count of matches) is 0 then set matches to every track of library playlist 1 whose name is targetName and artist is targetArtist and album is targetAlbum
    if (count of matches) is not 1 then error "ジャケット対象曲が一意ではありません: count=" & (count of matches)
    set targetTrack to item 1 of matches
    if (name of targetTrack is not targetName) or (artist of targetTrack is not targetArtist) or (album of targetTrack is not targetAlbum) then error "ジャケット対象のメタデータが一致しません"
    set livePID to persistent ID of targetTrack
    set artworkCount to count of artworks of targetTrack
    repeat with artworkIndex from 1 to artworkCount
      set outputPath to outputPrefix & "-" & text -2 thru -1 of ("0" & (artworkIndex as text)) & ".bin"
      set fileRef to missing value
      try
        set artworkData to raw data of artwork artworkIndex of targetTrack
        set fileRef to open for access POSIX file outputPath with write permission
        set eof fileRef to 0
        write artworkData to fileRef starting at 0
        close access fileRef
      on error errorMessage number errorNumber
        try
          if fileRef is not missing value then close access fileRef
        end try
        error errorMessage number errorNumber
      end try
    end repeat
    return livePID & tab & (artworkCount as text)
  end tell
end run`

func RunSalvageArtworkExport(ctx context.Context, cfg SalvageArtworkConfig) error {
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
		if item.OriginalMetadata.ArtworkCount > 0 {
			selected = append(selected, item)
		}
	}
	if !cfg.Execute {
		fmt.Printf("DRY-RUN: XMLにジャケット存在記録がある%d曲を保全候補にします。Music・音源変更0件。--executeで複製します。\n", len(selected))
		return nil
	}
	output, err := filepath.Abs(cfg.OutputDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(output, 0o755); err != nil {
		return err
	}
	result := SalvageArtworkResult{
		SchemaVersion: 1, StartedAt: time.Now(), Execute: true,
		ValidationJSON: validationPath, OutputDir: output, Counts: make(map[string]int),
	}
	for index, item := range selected {
		entry := SalvageArtworkResultItem{
			PersistentID: item.PersistentID, ResolvedPersistentID: item.ResolvedPersistentID,
			Name: item.Name, ExpectedArtworkCount: item.OriginalMetadata.ArtworkCount,
		}
		fmt.Printf("[%d/%d] %s\n", index+1, len(selected), item.Name)
		if err := exportOneSalvageArtwork(ctx, output, item, &entry); err != nil {
			entry.Status = "error"
			entry.Error = err.Error()
		} else if entry.LiveArtworkCount == 0 {
			entry.Status = "not_available"
		} else {
			entry.Status = "exported"
		}
		result.Counts[entry.Status]++
		result.Items = append(result.Items, entry)
	}
	result.FinishedAt = time.Now()
	if err := writeJSONAtomic(filepath.Join(output, "artwork-result.json"), result); err != nil {
		return err
	}
	fmt.Printf("完了: exported=%d not_available=%d error=%d\n", result.Counts["exported"], result.Counts["not_available"], result.Counts["error"])
	fmt.Printf("結果: %s\n", filepath.Join(output, "artwork-result.json"))
	return nil
}

func exportOneSalvageArtwork(ctx context.Context, output string, item SalvageValidationItem, result *SalvageArtworkResultItem) error {
	lookupPID := item.ResolvedPersistentID
	if lookupPID == "" {
		lookupPID = item.PersistentID
	}
	prefix := filepath.Join(output, ".artwork-"+item.PersistentID+"-"+strconv.Itoa(os.Getpid()))
	defer func() {
		matches, _ := filepath.Glob(prefix + "-*.bin")
		for _, path := range matches {
			_ = os.Remove(path)
		}
	}()
	cmd := exec.CommandContext(ctx, "osascript", "-e", exportSalvageArtworkScript,
		lookupPID, item.OriginalMetadata.Name, item.OriginalMetadata.Artist, item.OriginalMetadata.Album, prefix)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("Musicジャケット読み取り: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	parts := strings.Split(strings.TrimSpace(stdout.String()), "\t")
	if len(parts) != 2 {
		return fmt.Errorf("Musicジャケット応答が不正です: %q", stdout.String())
	}
	result.ResolvedPersistentID = parts[0]
	count, err := strconv.Atoi(parts[1])
	if err != nil || count < 0 {
		return fmt.Errorf("Musicジャケット件数が不正です: %q", parts[1])
	}
	result.LiveArtworkCount = count
	if count == 0 {
		return nil
	}
	paths, err := filepath.Glob(prefix + "-*.bin")
	if err != nil {
		return err
	}
	sort.Strings(paths)
	if len(paths) != count {
		return fmt.Errorf("書き出したジャケット数が一致しません: live=%d files=%d", count, len(paths))
	}
	for index, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		contentType := http.DetectContentType(data)
		extension := artworkExtension(contentType)
		if extension == "" {
			return fmt.Errorf("未対応のジャケット形式です: %s", contentType)
		}
		destination := filepath.Join(output, fmt.Sprintf("%s-%02d%s", item.PersistentID, index+1, extension))
		if _, err := os.Lstat(destination); err == nil {
			return fmt.Errorf("出力先が既に存在します。上書きしません: %s", destination)
		} else if !os.IsNotExist(err) {
			return err
		}
		if err := os.Rename(path, destination); err != nil {
			return err
		}
		hash, err := sha256File(destination)
		if err != nil {
			return err
		}
		result.Files = append(result.Files, SalvageArtworkFile{Path: destination, Size: int64(len(data)), SHA256: hash, ContentType: contentType})
	}
	return nil
}

func artworkExtension(contentType string) string {
	switch strings.Split(contentType, ";")[0] {
	case "image/jpeg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/gif":
		return ".gif"
	case "image/tiff":
		return ".tiff"
	case "image/webp":
		return ".webp"
	default:
		return ""
	}
}
