package main

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const salvageSelectionID = "all_no_source_188_v1"

var salvageExpectedActions = map[string]int{
	"download_probe_uploaded_no_source": 163,
	"download_probe_unknown_no_source":  22,
	"download_probe_store_no_source":    3,
}

type SalvageVerifyConfig struct {
	ManifestJSON     string
	RecoveryPlanJSON string
	MusicXML         string
	OutputDir        string
}

type salvageManifest struct {
	SchemaVersion      int                             `json:"schema_version"`
	SelectionID        string                          `json:"selection_id"`
	RecoveryPlanSHA256 string                          `json:"recovery_plan_sha256"`
	Tracks             map[string]salvageManifestTrack `json:"tracks"`
	Runs               []salvageManifestRun            `json:"runs"`
}

type salvageManifestTrack struct {
	Status               string `json:"status"`
	OutputPath           string `json:"output_path"`
	SHA256               string `json:"sha256"`
	ResolvedPersistentID string `json:"resolved_persistent_id"`
	ResolveMethod        string `json:"resolve_method"`
}

type salvageManifestRun struct {
	Items []salvageManifestRunItem `json:"items"`
}

type salvageManifestRunItem struct {
	PersistentID string                     `json:"persistent_id"`
	Status       string                     `json:"status"`
	Candidates   []salvageManifestCandidate `json:"candidates"`
}

type salvageManifestCandidate struct {
	SourcePath string `json:"source_path"`
	RawPath    string `json:"raw_path"`
	Size       int64  `json:"size"`
	SHA256     string `json:"sha256"`
}

type salvageValidationCandidate struct {
	Path       string
	SourcePath string
	SHA256     string
	MatchScore int
}

type SalvageRejectedCandidate struct {
	Path       string `json:"path"`
	SourcePath string `json:"source_path,omitempty"`
	MatchScore int    `json:"match_score"`
	Status     string `json:"status"`
	Reason     string `json:"reason,omitempty"`
}

type SalvageOriginalMetadata struct {
	PersistentID        string    `json:"persistent_id"`
	Name                string    `json:"name"`
	Artist              string    `json:"artist,omitempty"`
	AlbumArtist         string    `json:"album_artist,omitempty"`
	AlbumRating         int       `json:"album_rating,omitempty"`
	AlbumRatingComputed bool      `json:"album_rating_computed,omitempty"`
	ArtworkCount        int       `json:"artwork_count,omitempty"`
	Composer            string    `json:"composer,omitempty"`
	Comment             string    `json:"comment,omitempty"`
	Album               string    `json:"album,omitempty"`
	Genre               string    `json:"genre,omitempty"`
	DurationMS          int64     `json:"duration_ms,omitempty"`
	DiscNumber          int       `json:"disc_number,omitempty"`
	DiscCount           int       `json:"disc_count,omitempty"`
	TrackNumber         int       `json:"track_number,omitempty"`
	TrackCount          int       `json:"track_count,omitempty"`
	Year                int       `json:"year,omitempty"`
	Compilation         bool      `json:"compilation,omitempty"`
	PlayCount           int       `json:"play_count,omitempty"`
	PlayDate            int64     `json:"play_date_unix,omitempty"`
	PlayDateUTC         time.Time `json:"play_date_utc,omitempty"`
	SkipCount           int       `json:"skip_count,omitempty"`
	SkipDate            time.Time `json:"skip_date,omitempty"`
	ReleaseDate         time.Time `json:"release_date,omitempty"`
	SortAlbum           string    `json:"sort_album,omitempty"`
	Rating              int       `json:"rating,omitempty"`
	Favorited           bool      `json:"favorited,omitempty"`
	DateAdded           time.Time `json:"date_added,omitempty"`
	DateModified        time.Time `json:"date_modified,omitempty"`
}

type SalvageValidationItem struct {
	PersistentID         string                     `json:"persistent_id"`
	ResolvedPersistentID string                     `json:"resolved_persistent_id,omitempty"`
	Name                 string                     `json:"name"`
	Action               string                     `json:"action"`
	Status               string                     `json:"status"`
	Reason               string                     `json:"reason,omitempty"`
	Path                 string                     `json:"path,omitempty"`
	Size                 int64                      `json:"size,omitempty"`
	SHA256               string                     `json:"sha256,omitempty"`
	DecodeChecked        bool                       `json:"decode_checked"`
	DurationMS           int64                      `json:"duration_ms,omitempty"`
	ExpectedDurationMS   int64                      `json:"expected_duration_ms,omitempty"`
	DurationDifferenceMS int64                      `json:"duration_difference_ms,omitempty"`
	DescriptiveTagsFound bool                       `json:"descriptive_tags_found"`
	CandidateCount       int                        `json:"candidate_count"`
	SelectedSourcePath   string                     `json:"selected_source_path,omitempty"`
	RejectedCandidates   []SalvageRejectedCandidate `json:"rejected_candidates,omitempty"`
	RecoveredTags        AudioFile                  `json:"recovered_tags,omitempty"`
	OriginalMetadata     SalvageOriginalMetadata    `json:"original_metadata"`
}

type SalvageValidationReport struct {
	SchemaVersion int                     `json:"schema_version"`
	CreatedAt     time.Time               `json:"created_at"`
	ReadOnly      bool                    `json:"read_only"`
	ManifestJSON  string                  `json:"manifest_json"`
	RecoveryPlan  string                  `json:"recovery_plan_json"`
	MusicXML      string                  `json:"music_xml"`
	Counts        map[string]int          `json:"counts"`
	Items         []SalvageValidationItem `json:"items"`
}

func RunSalvageVerify(ctx context.Context, cfg SalvageVerifyConfig) error {
	manifestPath, err := canonicalExistingFile(cfg.ManifestJSON)
	if err != nil {
		return fmt.Errorf("manifest: %w", err)
	}
	planPath, err := canonicalExistingFile(cfg.RecoveryPlanJSON)
	if err != nil {
		return fmt.Errorf("plan: %w", err)
	}
	xmlPath, err := canonicalExistingFile(cfg.MusicXML)
	if err != nil {
		return fmt.Errorf("music-xml: %w", err)
	}
	output, err := filepath.Abs(cfg.OutputDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(output, 0o755); err != nil {
		return err
	}

	var manifest salvageManifest
	if err := readJSONFile(manifestPath, &manifest); err != nil {
		return err
	}
	if manifest.SchemaVersion != 1 || manifest.SelectionID != salvageSelectionID {
		return errors.New("未対応または別対象のsalvage-manifest.jsonです")
	}
	var plan RecoveryPlan
	if err := readJSONFile(planPath, &plan); err != nil {
		return err
	}
	if plan.SchemaVersion != 1 || !plan.ReadOnly {
		return errors.New("未対応または読み取り専用でないrecovery-plan.jsonです")
	}
	planHash, err := sha256File(planPath)
	if err != nil {
		return err
	}
	if !strings.EqualFold(planHash, manifest.RecoveryPlanSHA256) {
		return errors.New("manifestと復旧計画のSHA-256が一致しません")
	}
	tracks, err := selectSalvageTracks(plan.Tracks)
	if err != nil {
		return err
	}
	library, err := ReadMusicLibrary(xmlPath, "")
	if err != nil {
		return err
	}
	originalByPID := make(map[string]*MusicTrack, len(library.Tracks))
	for _, track := range library.Tracks {
		if track != nil && track.PersistentID != "" {
			originalByPID[track.PersistentID] = track
		}
	}

	report := SalvageValidationReport{
		SchemaVersion: 1,
		CreatedAt:     time.Now(),
		ReadOnly:      true,
		ManifestJSON:  manifestPath,
		RecoveryPlan:  planPath,
		MusicXML:      xmlPath,
		Counts:        make(map[string]int),
	}
	filesDir := filepath.Join(filepath.Dir(manifestPath), "files")
	for index, track := range tracks {
		if err := ctx.Err(); err != nil {
			return err
		}
		manifestTrack := manifest.Tracks[track.PersistentID]
		candidates := salvageValidationCandidates(track, manifestTrack, manifest.Runs, filesDir)
		item := validateSalvageItem(ctx, track, manifestTrack, originalByPID[track.PersistentID], filesDir, candidates)
		report.Items = append(report.Items, item)
		report.Counts[item.Status]++
		if item.Status != "missing" && item.Status != "validated_audio" {
			fmt.Printf("[%d/%d] %s: %s\n", index+1, len(tracks), item.Name, item.Status)
		} else if (index+1)%25 == 0 {
			fmt.Printf("検証進捗: %d/%d\n", index+1, len(tracks))
		}
	}

	if err := writeJSONAtomic(filepath.Join(output, "salvage-validation.json"), report); err != nil {
		return err
	}
	if err := writeSalvageValidationCSV(filepath.Join(output, "salvage-validation.csv"), report.Items); err != nil {
		return err
	}
	metadata := make([]SalvageOriginalMetadata, 0, len(report.Items))
	for _, item := range report.Items {
		metadata = append(metadata, item.OriginalMetadata)
	}
	if err := writeJSONAtomic(filepath.Join(output, "metadata-restoration.json"), metadata); err != nil {
		return err
	}
	missing := report.Counts["missing"]
	valid := report.Counts["validated_audio"]
	issues := len(report.Items) - missing - valid
	fmt.Println("=== 一時ダウンロード救出検証（Music変更なし） ===")
	fmt.Printf("対象=%d 正常=%d 未取得=%d 取得済み要確認=%d\n", len(report.Items), valid, missing, issues)
	fmt.Printf("JSON: %s\n", filepath.Join(output, "salvage-validation.json"))
	fmt.Printf("CSV: %s\n", filepath.Join(output, "salvage-validation.csv"))
	fmt.Printf("タグ復元元: %s\n", filepath.Join(output, "metadata-restoration.json"))
	return nil
}

func selectSalvageTracks(all []RecoveryPlanTrack) ([]RecoveryPlanTrack, error) {
	counts := make(map[string]int)
	seen := make(map[string]bool)
	var selected []RecoveryPlanTrack
	for _, track := range all {
		if _, ok := salvageExpectedActions[track.Action]; !ok {
			continue
		}
		if track.PersistentID == "" || seen[track.PersistentID] {
			return nil, fmt.Errorf("no-source Persistent IDが空または重複しています: %s", track.PersistentID)
		}
		seen[track.PersistentID] = true
		counts[track.Action]++
		selected = append(selected, track)
	}
	for action, expected := range salvageExpectedActions {
		if counts[action] != expected {
			return nil, fmt.Errorf("安全条件: %s=%d、期待=%d", action, counts[action], expected)
		}
	}
	if len(selected) != 188 {
		return nil, fmt.Errorf("安全条件: no-source合計=%d、期待=188", len(selected))
	}
	sort.Slice(selected, func(i, j int) bool { return selected[i].PersistentID < selected[j].PersistentID })
	return selected, nil
}

func salvageValidationCandidates(track RecoveryPlanTrack, manifest salvageManifestTrack, runs []salvageManifestRun, filesDir string) []salvageValidationCandidate {
	seen := make(map[string]bool)
	var result []salvageValidationCandidate
	for _, run := range runs {
		for _, item := range run.Items {
			if item.PersistentID != track.PersistentID || item.Status != "captured" {
				continue
			}
			for _, candidate := range item.Candidates {
				if candidate.RawPath == "" || seen[candidate.RawPath] {
					continue
				}
				seen[candidate.RawPath] = true
				result = append(result, salvageValidationCandidate{
					Path: candidate.RawPath, SourcePath: candidate.SourcePath, SHA256: candidate.SHA256,
					MatchScore: salvageCandidateMatchScore(candidate.SourcePath, track),
				})
			}
		}
	}
	if manifest.OutputPath != "" && !seen[manifest.OutputPath] {
		if _, err := os.Stat(manifest.OutputPath); err == nil {
			result = append(result, salvageValidationCandidate{Path: manifest.OutputPath, SHA256: manifest.SHA256, MatchScore: -1})
			seen[manifest.OutputPath] = true
		}
	}
	if len(result) == 0 {
		matches, _ := filepath.Glob(filepath.Join(filesDir, track.PersistentID+" - *.m4a"))
		for _, path := range matches {
			if !seen[path] {
				result = append(result, salvageValidationCandidate{Path: path, MatchScore: -2})
			}
		}
	}
	// A process crash can happen after a temporary download was copied but before
	// the candidate was committed to the manifest. Raw captures are immutable, so
	// include every on-disk candidate and let duration plus a full decode decide.
	rawPattern := filepath.Join(filepath.Dir(filesDir), "captures", track.PersistentID, "*", "*.raw")
	rawMatches, _ := filepath.Glob(rawPattern)
	for _, path := range rawMatches {
		if seen[path] {
			continue
		}
		seen[path] = true
		result = append(result, salvageValidationCandidate{Path: path, MatchScore: -3})
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].MatchScore != result[j].MatchScore {
			return result[i].MatchScore > result[j].MatchScore
		}
		iInfo, _ := os.Stat(result[i].Path)
		jInfo, _ := os.Stat(result[j].Path)
		var iSize, jSize int64
		if iInfo != nil {
			iSize = iInfo.Size()
		}
		if jInfo != nil {
			jSize = jInfo.Size()
		}
		if iSize != jSize {
			return iSize > jSize
		}
		return result[i].Path < result[j].Path
	})
	return result
}

func salvageCandidateMatchScore(sourcePath string, track RecoveryPlanTrack) int {
	source := salvageMetadataKey(filepath.Dir(sourcePath))
	name := salvageMetadataKey(track.Name)
	album := salvageMetadataKey(track.Album)
	artist := salvageMetadataKey(track.Artist)
	score := 0
	if name != "" && strings.Contains(source, name) {
		score += 10000 + len([]rune(name))
	}
	if album != "" && strings.Contains(source, album) {
		score += 1000 + len([]rune(album))
	}
	if artist != "" && strings.Contains(source, artist) {
		score += 100 + len([]rune(artist))
	}
	return score
}

func salvageMetadataKey(value string) string {
	value = normalizeText(value)
	var builder strings.Builder
	for _, r := range value {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			builder.WriteRune(r)
		}
	}
	return builder.String()
}

func validateSalvageItem(ctx context.Context, plan RecoveryPlanTrack, manifest salvageManifestTrack, original *MusicTrack, filesDir string, candidates []salvageValidationCandidate) SalvageValidationItem {
	base := SalvageValidationItem{
		PersistentID:         plan.PersistentID,
		ResolvedPersistentID: manifest.ResolvedPersistentID,
		Name:                 plan.Name,
		Action:               plan.Action,
		Status:               "missing",
		CandidateCount:       len(candidates),
	}
	if original != nil {
		base.OriginalMetadata = originalSalvageMetadata(original)
		base.ExpectedDurationMS = original.DurationMS
		if original.Name != plan.Name || original.Artist != plan.Artist || original.Album != plan.Album {
			base.Status = "metadata_mismatch"
			base.Reason = "復旧計画と監査XMLの曲名・アーティスト・アルバムが一致しません"
			return base
		}
	} else {
		base.Status = "metadata_missing"
		base.Reason = "監査XMLに旧Persistent IDがありません"
		return base
	}
	if len(candidates) == 0 {
		return base
	}
	var firstFailure *SalvageValidationItem
	var rejected []SalvageRejectedCandidate
	for _, candidate := range candidates {
		attempt := validateSalvageCandidate(ctx, base, candidate, filesDir)
		if attempt.Status == "validated_audio" {
			attempt.RejectedCandidates = rejected
			return attempt
		}
		rejected = append(rejected, SalvageRejectedCandidate{
			Path: candidate.Path, SourcePath: candidate.SourcePath, MatchScore: candidate.MatchScore,
			Status: attempt.Status, Reason: attempt.Reason,
		})
		if firstFailure == nil {
			copy := attempt
			firstFailure = &copy
		}
	}
	firstFailure.RejectedCandidates = rejected
	return *firstFailure
}

func validateSalvageCandidate(ctx context.Context, base SalvageValidationItem, candidate salvageValidationCandidate, filesDir string) SalvageValidationItem {
	item := base
	item.Path = candidate.Path
	item.SelectedSourcePath = candidate.SourcePath
	item.Status = "stat_failed"
	info, err := os.Stat(candidate.Path)
	if err != nil {
		item.Reason = err.Error()
		return item
	}
	item.Size = info.Size()
	if info.Size() == 0 {
		item.Status = "empty"
		item.Reason = "0バイト"
		return item
	}
	item.SHA256, err = sha256File(candidate.Path)
	if err != nil {
		item.Status = "hash_failed"
		item.Reason = err.Error()
		return item
	}
	if candidate.SHA256 != "" && !strings.EqualFold(candidate.SHA256, item.SHA256) {
		item.Status = "manifest_hash_mismatch"
		item.Reason = "候補記録後にファイル内容が変わっています"
		return item
	}
	audio, inspectErr := inspectAudioFile(filesDir, "salvage", candidate.Path, false)
	if inspectErr != nil {
		item.Status = "container_invalid"
		item.Reason = inspectErr.Error()
		return item
	}
	item.RecoveredTags = audio
	item.DurationMS = audio.DurationMS
	item.DescriptiveTagsFound = audio.Title != "" || audio.Artist != "" || audio.Album != ""
	if audio.DurationMS <= 0 {
		item.Status = "container_invalid"
		item.Reason = audio.MetadataError
		if item.Reason == "" {
			item.Reason = "再生時間を取得できません"
		}
		return item
	}
	item.DurationDifferenceMS = int64(math.Abs(float64(item.DurationMS - item.ExpectedDurationMS)))
	tolerance := int64(math.Max(1000, float64(item.ExpectedDurationMS)*0.005))
	if item.ExpectedDurationMS > 0 && item.DurationDifferenceMS > tolerance {
		item.Status = "duration_mismatch"
		item.Reason = fmt.Sprintf("再生時間差%dms（許容%dms）", item.DurationDifferenceMS, tolerance)
		return item
	}
	if err := verifyAudioDecode(ctx, candidate.Path); err != nil {
		item.Status = "decode_failed"
		item.Reason = err.Error()
		return item
	}
	item.DecodeChecked = true
	item.Status = "validated_audio"
	return item
}

func findSalvageFile(persistentID, manifestPath, filesDir string) (string, error) {
	if manifestPath != "" {
		if info, err := os.Stat(manifestPath); err == nil && info.Mode().IsRegular() {
			return manifestPath, nil
		}
	}
	matches, err := filepath.Glob(filepath.Join(filesDir, persistentID+" - *.m4a"))
	if err != nil {
		return "", err
	}
	if len(matches) == 0 {
		return "", nil
	}
	if len(matches) != 1 {
		return "", fmt.Errorf("同じ旧Persistent IDの救出ファイルが%d件あります", len(matches))
	}
	return matches[0], nil
}

func originalSalvageMetadata(track *MusicTrack) SalvageOriginalMetadata {
	return SalvageOriginalMetadata{
		PersistentID: track.PersistentID,
		Name:         track.Name, Artist: track.Artist, AlbumArtist: track.AlbumArtist,
		AlbumRating: track.AlbumRating, AlbumRatingComputed: track.AlbumRatingComputed,
		ArtworkCount: track.ArtworkCount, Composer: track.Composer, Comment: track.Comment,
		Album: track.Album, Genre: track.Genre,
		DurationMS: track.DurationMS, DiscNumber: track.DiscNumber, DiscCount: track.DiscCount,
		TrackNumber: track.TrackNumber, TrackCount: track.TrackCount, Year: track.Year,
		Compilation: track.Compilation, PlayCount: track.PlayCount, PlayDate: track.PlayDate,
		PlayDateUTC: track.PlayDateUTC,
		SkipCount:   track.SkipCount, SkipDate: track.SkipDate, ReleaseDate: track.ReleaseDate,
		SortAlbum: track.SortAlbum,
		Rating:    track.Rating, Favorited: track.Favorited, DateAdded: track.DateAdded, DateModified: track.DateModified,
	}
}

func writeSalvageValidationCSV(path string, items []SalvageValidationItem) error {
	return writeCSVAtomic(path, func(writer *csv.Writer) error {
		if err := writer.Write([]string{"status", "persistent_id", "resolved_persistent_id", "action", "name", "artist", "album", "path", "size", "sha256", "decode_checked", "duration_ms", "expected_duration_ms", "duration_difference_ms", "descriptive_tags_found", "reason"}); err != nil {
			return err
		}
		for _, item := range items {
			if err := writer.Write([]string{
				item.Status, item.PersistentID, item.ResolvedPersistentID, item.Action, item.Name,
				item.OriginalMetadata.Artist, item.OriginalMetadata.Album, item.Path,
				strconv.FormatInt(item.Size, 10), item.SHA256, strconv.FormatBool(item.DecodeChecked),
				strconv.FormatInt(item.DurationMS, 10), strconv.FormatInt(item.ExpectedDurationMS, 10),
				strconv.FormatInt(item.DurationDifferenceMS, 10), strconv.FormatBool(item.DescriptiveTagsFound), item.Reason,
			}); err != nil {
				return err
			}
		}
		return nil
	})
}
