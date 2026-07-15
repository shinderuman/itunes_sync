package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

func RunAudit(ctx context.Context, cfg AuditConfig) error {
	started := time.Now()
	if err := ValidateAuditPaths(&cfg); err != nil {
		return err
	}
	if err := os.MkdirAll(cfg.OutputDir, 0o755); err != nil {
		return err
	}

	fmt.Println("=== iTunes Match / Music 読み取り専用監査 ===")
	fmt.Println("このコマンドはMusic、外付け音源、バックアップを変更しません。")
	fmt.Printf("外付け音源: %s\n", cfg.MediaRoot)
	fmt.Printf("バックアップ: %s\n", cfg.BackupRoot)
	fmt.Printf("監査出力: %s\n\n", cfg.OutputDir)

	xmlPath, cloudPath, err := PrepareMusicSnapshots(ctx, cfg)
	if err != nil {
		return err
	}

	type scanResult struct {
		name  string
		files []AudioFile
		err   error
	}
	results := make(chan scanResult, 2)
	go func() {
		fmt.Println("外付け音源を走査しています...")
		files, scanErr := ScanAudioFiles(ctx, cfg.MediaRoot, "media", cfg.Workers, cfg.SkipMetadata)
		results <- scanResult{name: "media", files: files, err: scanErr}
	}()
	go func() {
		fmt.Println("バックアップ音源を走査しています...")
		files, scanErr := ScanAudioFiles(ctx, cfg.BackupRoot, "backup", cfg.Workers, cfg.SkipMetadata)
		results <- scanResult{name: "backup", files: files, err: scanErr}
	}()

	var mediaFiles, backupFiles []AudioFile
	for i := 0; i < 2; i++ {
		result := <-results
		if result.err != nil {
			return fmt.Errorf("%sの走査に失敗しました: %w", result.name, result.err)
		}
		if result.name == "media" {
			mediaFiles = result.files
		} else {
			backupFiles = result.files
		}
	}
	fmt.Printf("外付け音源: %d、バックアップ音源: %d\n", len(mediaFiles), len(backupFiles))

	androidPlaylists, err := ReadAndroidPlaylists(cfg.BackupRoot)
	if err != nil {
		return err
	}

	var library *MusicLibrary
	if !cfg.SkipMusic {
		fmt.Println("MusicライブラリXMLとクラウド状況を照合しています...")
		library, err = ReadMusicLibrary(xmlPath, cloudPath)
		if err != nil {
			return err
		}
		fmt.Printf("Musicライブラリ: %d曲、%dプレイリスト\n", len(library.Tracks), len(library.Playlists))
	}

	fmt.Println("ファイル差分とメタデータ一致を計算しています...")
	mediaIndex := buildAudioIndex(mediaFiles)
	backupIndex := buildAudioIndex(backupFiles)
	comparisons := compareBackupToMedia(backupFiles, mediaIndex)

	var trackAudits []TrackAudit
	if library != nil {
		trackAudits = auditMusicTracks(library, mediaIndex, backupIndex, cfg.MediaRoot, cfg.BackupRoot)
	}

	result := AuditResult{
		Summary: AuditSummary{
			RunID:            filepath.Base(cfg.OutputDir),
			StartedAt:        started,
			FinishedAt:       time.Now(),
			ReadOnly:         true,
			MediaFiles:       len(mediaFiles),
			BackupFiles:      len(backupFiles),
			MusicTracks:      musicTrackCount(library),
			MusicPlaylists:   musicPlaylistCount(library),
			AndroidPlaylists: len(androidPlaylists),
			TrackStates:      make(map[string]int),
			Recommendations:  make(map[string]int),
			CloudStatuses:    make(map[string]int),
			MetadataErrors:   make(map[string]int),
		},
		Config:           cfg,
		Library:          library,
		Tracks:           trackAudits,
		PathComparisons:  comparisons,
		AndroidPlaylists: androidPlaylists,
		InputSHA256:      make(map[string]string),
	}
	populateSummary(&result, mediaFiles, backupFiles)
	if xmlPath != "" {
		if hash, hashErr := sha256File(xmlPath); hashErr == nil {
			result.InputSHA256["music_library_xml"] = hash
		}
	}
	if cloudPath != "" {
		if hash, hashErr := sha256File(cloudPath); hashErr == nil {
			result.InputSHA256["cloud_tracks_json"] = hash
		}
	}

	fmt.Println("監査レポートを書き出しています...")
	if err := WriteAuditReports(cfg.OutputDir, result, mediaFiles, backupFiles); err != nil {
		return err
	}
	fmt.Println()
	fmt.Println("監査が完了しました。入力データへの書き込みは0件です。")
	fmt.Printf("レポート: %s\n", filepath.Join(cfg.OutputDir, "report.html"))
	fmt.Printf("要約: %s\n", filepath.Join(cfg.OutputDir, "summary.json"))
	return nil
}

func compareBackupToMedia(backupFiles []AudioFile, mediaIndex *audioIndex) []PathComparison {
	comparisons := make([]PathComparison, 0, len(backupFiles))
	for i := range backupFiles {
		backup := &backupFiles[i]
		exact := len(mediaIndex.byRelativePath[normalizePath(backup.RelativePath)]) != 0
		comparison := PathComparison{
			BackupRelativePath: backup.RelativePath,
			BackupPath:         backup.Path,
			ExactPathInMedia:   exact,
			EquivalentInMedia:  MatchResult{Confidence: "none"},
		}
		if !exact {
			comparison.EquivalentInMedia = matchAudioFile(backup, mediaIndex)
		}
		comparisons = append(comparisons, comparison)
	}
	return comparisons
}

func auditMusicTracks(library *MusicLibrary, mediaIndex, backupIndex *audioIndex, mediaRoot, backupRoot string) []TrackAudit {
	memberships := BuildPlaylistMemberships(library)
	trackIDs := make([]int, 0, len(library.Tracks))
	for trackID := range library.Tracks {
		trackIDs = append(trackIDs, trackID)
	}
	sort.Ints(trackIDs)
	result := make([]TrackAudit, 0, len(trackIDs))
	for _, trackID := range trackIDs {
		track := library.Tracks[trackID]
		state := classifyTrackState(track)
		audit := TrackAudit{
			Track:              track,
			State:              state,
			Recommendation:     "none",
			Reason:             "ローカル音源が存在します",
			MediaMatch:         MatchResult{Confidence: "none"},
			BackupMatch:        MatchResult{Confidence: "none"},
			PlaylistMembership: memberships[trackID],
		}
		if state != "healthy_local" {
			audit.MediaMatch = matchMusicTrack(track, mediaIndex, mediaRoot)
			audit.BackupMatch = matchMusicTrack(track, backupIndex, backupRoot)
			audit.Recommendation, audit.Reason = recommendTrackAction(track, state, audit.MediaMatch, audit.BackupMatch)
		}
		result = append(result, audit)
	}
	return result
}

func classifyTrackState(track *MusicTrack) string {
	if track.LocalExists {
		return "healthy_local"
	}
	status := strings.ToLower(strings.TrimSpace(track.CloudStatus))
	switch status {
	case "removed", "error", "no longer available":
		return "broken_cloud"
	case "ineligible", "duplicate", "not uploaded":
		return "cloud_issue"
	}
	if track.LocationPath != "" {
		return "missing_local_file"
	}
	if status == "" || status == "unknown" {
		return "no_local_unknown"
	}
	return "cloud_only"
}

func recommendTrackAction(track *MusicTrack, state string, mediaMatch, backupMatch MatchResult) (string, string) {
	mediaCertain := certainMatch(mediaMatch)
	backupCertain := certainMatch(backupMatch)
	matchAmbiguous := ambiguousMatch(mediaMatch) || ambiguousMatch(backupMatch)
	switch state {
	case "broken_cloud":
		switch {
		case mediaCertain:
			return "restore_candidate", "クラウド異常。外付けに一意な音源候補があります"
		case backupCertain:
			return "restore_candidate", "クラウド異常。バックアップに一意な音源候補があります"
		case matchAmbiguous:
			return "manual_review", "クラウド異常ですが音源候補が複数あります"
		default:
			return "unrecoverable_from_sources", "クラウド異常かつ手元の音源候補が見つかりません"
		}
	case "missing_local_file":
		switch {
		case mediaCertain || backupCertain:
			return "relink_or_restore", "Musicが参照するローカルファイルがなく、一意な代替音源があります"
		case matchAmbiguous:
			return "manual_review", "Musicが参照するローカルファイルがなく、候補が複数あります"
		default:
			return "needs_download_probe", "ローカルファイルも代替音源もありません。クラウド取得可否の確認が必要です"
		}
	case "cloud_issue":
		if mediaCertain || backupCertain {
			return "manual_review", fmt.Sprintf("クラウド状況が%sです。音源はありますが原因別の処理が必要です", track.CloudStatus)
		}
		return "manual_review", fmt.Sprintf("クラウド状況が%sで、確実な音源候補がありません", track.CloudStatus)
	case "cloud_only":
		if mediaCertain || backupCertain {
			return "needs_download_probe", "クラウド上のみで手元に対応音源があります。削除前にダウンロード試験が必要です"
		}
		return "none", "クラウド上のみの曲です。現在の情報だけでは異常と断定しません"
	case "no_local_unknown":
		if mediaCertain || backupCertain {
			return "manual_review", "クラウド状況が不明で手元に対応音源があります"
		}
		return "manual_review", "クラウド状況とローカル音源の両方が確認できません"
	default:
		return "none", "変更不要"
	}
}

func certainMatch(result MatchResult) bool {
	return result.Confidence == "exact_path" || result.Confidence == "high"
}

func ambiguousMatch(result MatchResult) bool {
	return result.Confidence == "ambiguous" || result.Confidence == "low"
}

func populateSummary(result *AuditResult, mediaFiles, backupFiles []AudioFile) {
	for _, comparison := range result.PathComparisons {
		if comparison.ExactPathInMedia {
			result.Summary.BackupExactPathInMedia++
		} else {
			result.Summary.BackupPathAbsentFromMedia++
			if certainMatch(comparison.EquivalentInMedia) {
				result.Summary.BackupEquivalentElsewhere++
			}
		}
	}
	for _, audit := range result.Tracks {
		result.Summary.TrackStates[audit.State]++
		result.Summary.Recommendations[audit.Recommendation]++
		status := strings.TrimSpace(audit.Track.CloudStatus)
		if status == "" {
			status = "(missing)"
		}
		result.Summary.CloudStatuses[status]++
	}
	for _, playlist := range result.AndroidPlaylists {
		result.Summary.AndroidPlaylistEntries += len(playlist.Entries)
		result.Summary.AndroidPlaylistMissingEntries += len(playlist.Missing) + len(playlist.UnsafeEntries)
	}
	for _, file := range mediaFiles {
		if file.MetadataError != "" {
			result.Summary.MetadataErrors["media"]++
		}
	}
	for _, file := range backupFiles {
		if file.MetadataError != "" {
			result.Summary.MetadataErrors["backup"]++
		}
	}
}

func musicTrackCount(library *MusicLibrary) int {
	if library == nil {
		return 0
	}
	return len(library.Tracks)
}

func musicPlaylistCount(library *MusicLibrary) int {
	if library == nil {
		return 0
	}
	return len(library.Playlists)
}
