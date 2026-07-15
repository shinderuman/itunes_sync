package main

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type RecoveryPlan struct {
	SchemaVersion int                    `json:"schema_version"`
	CreatedAt     time.Time              `json:"created_at"`
	ReadOnly      bool                   `json:"read_only"`
	AuditJSON     string                 `json:"audit_json"`
	AuditSHA256   string                 `json:"audit_sha256"`
	Counts        map[string]int         `json:"counts"`
	Tracks        []RecoveryPlanTrack    `json:"tracks"`
	Playlists     []RecoveryPlanPlaylist `json:"playlists"`
}

type RecoveryPlanTrack struct {
	PersistentID       string               `json:"persistent_id"`
	Name               string               `json:"name"`
	Artist             string               `json:"artist,omitempty"`
	Album              string               `json:"album,omitempty"`
	State              string               `json:"state"`
	CloudStatus        string               `json:"cloud_status,omitempty"`
	Action             string               `json:"action"`
	SourceKind         string               `json:"source_kind,omitempty"`
	SourcePath         string               `json:"source_path,omitempty"`
	SourceRelative     string               `json:"source_relative_path,omitempty"`
	SourceConfidence   string               `json:"source_confidence,omitempty"`
	SourceScore        int                  `json:"source_score,omitempty"`
	SourceReasons      string               `json:"source_reasons,omitempty"`
	BlockingReason     string               `json:"blocking_reason,omitempty"`
	PlaylistMembership []PlaylistMembership `json:"playlist_membership,omitempty"`
}

type RecoveryPlanPlaylist struct {
	Name         string `json:"name"`
	PersistentID string `json:"persistent_id"`
	Affected     int    `json:"affected_tracks"`
	Occurrences  int    `json:"affected_occurrences"`
}

func RunRecoveryPlan(_ context.Context, cfg RecoveryPlanConfig) error {
	auditPath, err := canonicalExistingFile(cfg.AuditJSON)
	if err != nil {
		return fmt.Errorf("audit: %w", err)
	}
	var audit AuditResult
	if err := readJSONFile(auditPath, &audit); err != nil {
		return err
	}
	if !audit.Summary.ReadOnly {
		return errors.New("読み取り専用監査のaudit.jsonではありません")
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
	if err := os.MkdirAll(output, 0o755); err != nil {
		return err
	}
	auditHash, err := sha256File(auditPath)
	if err != nil {
		return err
	}

	plan := RecoveryPlan{
		SchemaVersion: 1,
		CreatedAt:     time.Now(),
		ReadOnly:      true,
		AuditJSON:     auditPath,
		AuditSHA256:   auditHash,
		Counts:        make(map[string]int),
	}
	sourceUsers := make(map[string][]int)
	playlistTracks := make(map[string]map[string]struct{})
	playlistOccurrences := make(map[string]int)
	playlistNames := make(map[string]string)

	for _, item := range audit.Tracks {
		if item.Track == nil || item.State == "healthy_local" {
			continue
		}
		entry := buildRecoveryPlanTrack(item)
		index := len(plan.Tracks)
		plan.Tracks = append(plan.Tracks, entry)
		if entry.SourcePath != "" {
			key := normalizePath(entry.SourcePath)
			sourceUsers[key] = append(sourceUsers[key], index)
		}
		for _, membership := range entry.PlaylistMembership {
			pid := membership.PlaylistPersistentID
			if playlistTracks[pid] == nil {
				playlistTracks[pid] = make(map[string]struct{})
			}
			playlistTracks[pid][entry.PersistentID] = struct{}{}
			playlistOccurrences[pid]++
			playlistNames[pid] = membership.PlaylistName
		}
	}

	for _, indexes := range sourceUsers {
		if len(indexes) < 2 {
			continue
		}
		for _, index := range indexes {
			entry := &plan.Tracks[index]
			entry.BlockingReason = "同じローカル音源候補が複数の旧曲へ割り当てられています"
			if strings.HasPrefix(entry.Action, "restore_") {
				entry.Action = "manual_review_source_collision"
			}
		}
	}

	for i := range plan.Tracks {
		plan.Counts[plan.Tracks[i].Action]++
	}
	for pid, tracks := range playlistTracks {
		plan.Playlists = append(plan.Playlists, RecoveryPlanPlaylist{
			Name: playlistNames[pid], PersistentID: pid,
			Affected: len(tracks), Occurrences: playlistOccurrences[pid],
		})
	}
	sort.Slice(plan.Tracks, func(i, j int) bool {
		if plan.Tracks[i].Action != plan.Tracks[j].Action {
			return plan.Tracks[i].Action < plan.Tracks[j].Action
		}
		return plan.Tracks[i].PersistentID < plan.Tracks[j].PersistentID
	})
	sort.Slice(plan.Playlists, func(i, j int) bool {
		if plan.Playlists[i].Affected != plan.Playlists[j].Affected {
			return plan.Playlists[i].Affected > plan.Playlists[j].Affected
		}
		return plan.Playlists[i].Name < plan.Playlists[j].Name
	})

	if err := writeJSONAtomic(filepath.Join(output, "recovery-plan.json"), plan); err != nil {
		return err
	}
	if err := writeRecoveryPlanCSV(filepath.Join(output, "recovery-plan.csv"), plan.Tracks); err != nil {
		return err
	}
	var noSource []RecoveryPlanTrack
	for _, track := range plan.Tracks {
		if strings.Contains(track.Action, "no_source") {
			noSource = append(noSource, track)
		}
	}
	if err := writeRecoveryPlanCSV(filepath.Join(output, "no-source.csv"), noSource); err != nil {
		return err
	}
	fmt.Println("=== 復旧計画（読み取り専用） ===")
	keys := make([]string, 0, len(plan.Counts))
	for key := range plan.Counts {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		fmt.Printf("%s: %d\n", key, plan.Counts[key])
	}
	fmt.Printf("影響プレイリスト: %d\n", len(plan.Playlists))
	fmt.Printf("計画: %s\n", filepath.Join(output, "recovery-plan.json"))
	fmt.Printf("手元音源なし一覧: %s (%d曲)\n", filepath.Join(output, "no-source.csv"), len(noSource))
	return nil
}

func buildRecoveryPlanTrack(item TrackAudit) RecoveryPlanTrack {
	track := item.Track
	entry := RecoveryPlanTrack{
		PersistentID: track.PersistentID,
		Name:         track.Name, Artist: track.Artist, Album: track.Album,
		State: item.State, CloudStatus: strings.ToLower(strings.TrimSpace(track.CloudStatus)),
		PlaylistMembership: append([]PlaylistMembership(nil), item.PlaylistMembership...),
	}
	kind, match, sourceErr := selectCertainRestoreSource(item)
	if sourceErr == nil && match.Best != nil {
		entry.SourceKind = kind
		entry.SourcePath = match.Best.Path
		entry.SourceRelative = match.Best.RelativePath
		entry.SourceConfidence = match.Confidence
		entry.SourceScore = match.Best.Score
		entry.SourceReasons = match.Best.Reasons
	}
	hasSource := entry.SourcePath != ""
	switch item.State {
	case "broken_cloud":
		if hasSource {
			entry.Action = "restore_broken_cloud_from_local"
		} else {
			entry.Action = "manual_review_no_source"
		}
	case "missing_local_file":
		if hasSource {
			entry.Action = "restore_missing_local_from_local"
		} else {
			entry.Action = "download_probe_missing_local_no_source"
		}
	case "cloud_only":
		switch entry.CloudStatus {
		case "uploaded":
			if hasSource {
				entry.Action = "restore_uploaded_from_local"
			} else {
				entry.Action = "download_probe_uploaded_no_source"
			}
		case "matched", "purchased":
			if hasSource {
				entry.Action = "download_probe_store_with_local_fallback"
			} else {
				entry.Action = "download_probe_store_no_source"
			}
		default:
			if hasSource {
				entry.Action = "download_probe_cloud_with_local_fallback"
			} else {
				entry.Action = "download_probe_cloud_no_source"
			}
		}
	case "no_local_unknown":
		if hasSource {
			entry.Action = "download_probe_unknown_with_local_fallback"
		} else {
			entry.Action = "download_probe_unknown_no_source"
		}
	default:
		entry.Action = "manual_review_" + item.State
	}
	if !hasSource && sourceErr != nil && !strings.Contains(entry.Action, "no_source") {
		entry.BlockingReason = sourceErr.Error()
	}
	return entry
}

func writeRecoveryPlanCSV(path string, tracks []RecoveryPlanTrack) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	writer := csv.NewWriter(file)
	records := [][]string{{"action", "persistent_id", "name", "artist", "album", "cloud_status", "source_kind", "source_path", "source_score", "blocking_reason"}}
	for _, track := range tracks {
		records = append(records, []string{track.Action, track.PersistentID, track.Name, track.Artist, track.Album, track.CloudStatus, track.SourceKind, track.SourcePath, strconv.Itoa(track.SourceScore), track.BlockingReason})
	}
	if err := writer.WriteAll(records); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}

func readAuditForRecoveryPlan(path string) (*AuditResult, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var audit AuditResult
	if err := json.NewDecoder(file).Decode(&audit); err != nil {
		return nil, err
	}
	return &audit, nil
}
