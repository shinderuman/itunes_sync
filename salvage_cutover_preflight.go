package main

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type SalvageCutoverPreflightConfig struct {
	RestorePlanJSON string
	MediaRoot       string
	OutputDir       string
}

type salvageLiveRequest struct {
	HistoricalPersistentID string `json:"historical_persistent_id"`
	CurrentPersistentID    string `json:"current_persistent_id"`
	Name                   string `json:"name"`
	Artist                 string `json:"artist"`
	Album                  string `json:"album"`
}

type SalvageLivePreflightItem struct {
	HistoricalPersistentID string                 `json:"historical_persistent_id"`
	PriorCurrentID         string                 `json:"prior_current_persistent_id"`
	ResolvedPersistentID   string                 `json:"resolved_persistent_id,omitempty"`
	ResolveMethod          string                 `json:"resolve_method,omitempty"`
	Name                   string                 `json:"name"`
	Artist                 string                 `json:"artist,omitempty"`
	Album                  string                 `json:"album,omitempty"`
	ClassName              string                 `json:"class_name,omitempty"`
	CloudStatus            string                 `json:"cloud_status,omitempty"`
	Location               string                 `json:"location,omitempty"`
	Memberships            []LivePlaylistSnapshot `json:"memberships,omitempty"`
	Status                 string                 `json:"status"`
	Reason                 string                 `json:"reason,omitempty"`
}

type SalvageCutoverPreflightReport struct {
	SchemaVersion   int                        `json:"schema_version"`
	CreatedAt       time.Time                  `json:"created_at"`
	ReadOnly        bool                       `json:"read_only"`
	RestorePlanJSON string                     `json:"restore_plan_json"`
	RestorePlanHash string                     `json:"restore_plan_sha256"`
	Counts          map[string]int             `json:"counts"`
	Items           []SalvageLivePreflightItem `json:"items"`
}

const inspectSalvageCutoverScript = `function run(argv) {
  const requested = JSON.parse(argv[0]);
  const music = Application("Music");
  const library = music.libraryPlaylists[0];
  const tracks = library.tracks;
  const ids = tracks.persistentID();
  const names = tracks.name();
  const artists = tracks.artist();
  const albums = tracks.album();
  const byPID = {};
  const byName = {};
  for (let i = 0; i < ids.length; i++) {
    if (!byPID[ids[i]]) byPID[ids[i]] = [];
    byPID[ids[i]].push(i);
    if (!byName[names[i]]) byName[names[i]] = [];
    byName[names[i]].push(i);
  }
  const results = [];
  const byResolvedPID = {};
  for (let r = 0; r < requested.length; r++) {
    const req = requested[r];
    let candidates = byPID[req.current_persistent_id] || [];
    let method = "persistent_id";
    if (candidates.length !== 1 || names[candidates[0]] !== req.name || artists[candidates[0]] !== req.artist || albums[candidates[0]] !== req.album) {
      const named = byName[req.name] || [];
      candidates = named.filter(i => artists[i] === req.artist && albums[i] === req.album);
      method = "exact_metadata";
      if (candidates.length !== 1) {
        candidates = named;
        method = "unique_name";
      }
      if (candidates.length > 1) {
        candidates = named.filter(i => artists[i] === req.artist);
        method = "name_artist";
      }
      if (candidates.length > 1) {
        candidates = named.filter(i => albums[i] === req.album);
        method = "name_album";
      }
    }
    const result = {
      historical_persistent_id: req.historical_persistent_id,
      prior_current_persistent_id: req.current_persistent_id,
      name: req.name,
      artist: req.artist,
      album: req.album,
      memberships: []
    };
    if (candidates.length !== 1) {
      result.status = candidates.length === 0 ? "not_found" : "ambiguous";
      result.reason = "Music候補数=" + candidates.length;
      results.push(result);
      continue;
    }
    const index = candidates[0];
    const track = tracks[index];
    result.resolved_persistent_id = ids[index];
    result.resolve_method = method;
    result.name = names[index];
    result.artist = artists[index];
    result.album = albums[index];
    result.class_name = String(track.class());
    result.cloud_status = String(track.cloudStatus());
    result.location = "";
    try {
      const location = track.location();
      result.location = location ? String(location) : "";
    } catch (_) {}
    result.status = "resolved";
    if (!byResolvedPID[result.resolved_persistent_id]) byResolvedPID[result.resolved_persistent_id] = [];
    byResolvedPID[result.resolved_persistent_id].push(result);
    results.push(result);
  }

  const playlists = music.userPlaylists();
  for (let i = 0; i < playlists.length; i++) {
    const playlist = playlists[i];
    let smart = true;
    let specialKind = "unknown";
    try {
      smart = playlist.smart();
      specialKind = String(playlist.specialKind());
    } catch (_) { continue; }
    if (smart || specialKind !== "none") continue;
    let playlistIDs;
    try { playlistIDs = playlist.tracks.persistentID(); } catch (_) { continue; }
    const positions = {};
    for (let j = 0; j < playlistIDs.length; j++) {
      if (!byResolvedPID[playlistIDs[j]]) continue;
      if (!positions[playlistIDs[j]]) positions[playlistIDs[j]] = [];
      positions[playlistIDs[j]].push(j + 1);
    }
    const playlistPID = playlist.persistentID();
    let parentPID = "";
    try {
      const parent = playlist.parent();
      if (parent) parentPID = parent.persistentID();
    } catch (_) {}
    for (const pid in positions) {
      const membership = {
        name: playlist.name(), persistent_id: playlistPID,
        parent_persistent_id: parentPID, smart: false,
        special_kind: "none", track_count: playlistIDs.length,
        target_positions: positions[pid]
      };
      for (let k = 0; k < byResolvedPID[pid].length; k++) byResolvedPID[pid][k].memberships.push(membership);
    }
  }
  return JSON.stringify({items: results});
}`

func RunSalvageCutoverPreflight(ctx context.Context, cfg SalvageCutoverPreflightConfig) error {
	planPath, err := canonicalExistingFile(cfg.RestorePlanJSON)
	if err != nil {
		return fmt.Errorf("restore-plan: %w", err)
	}
	var plan SalvageRestorePlan
	if err := readJSONFile(planPath, &plan); err != nil {
		return err
	}
	if plan.SchemaVersion != 1 || !plan.ReadOnly || len(plan.Items) != 163 || len(plan.Unrestorable) != 25 || plan.Counts["restorable"] != 163 {
		return errors.New("163曲復元可能・25曲未取得の最終salvage-restore-plan.jsonではありません")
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
	mediaRoot, err := canonicalExistingDir(cfg.MediaRoot)
	if err != nil {
		return fmt.Errorf("media-root: %w", err)
	}
	backupRoot, err := salvageTaggedCommonRoot(plan.Items)
	if err != nil {
		return err
	}

	requests := make([]salvageLiveRequest, 0, len(plan.Items))
	planByHistorical := make(map[string]SalvageRestorePlanItem, len(plan.Items))
	for _, item := range plan.Items {
		if item.CurrentCloudPersistentID == "" {
			return fmt.Errorf("現在クラウドIDが空です: %s", item.HistoricalPersistentID)
		}
		requests = append(requests, salvageLiveRequest{
			HistoricalPersistentID: item.HistoricalPersistentID,
			CurrentPersistentID:    item.CurrentCloudPersistentID,
			Name:                   item.Metadata.Name, Artist: item.Metadata.Artist, Album: item.Metadata.Album,
		})
		planByHistorical[item.HistoricalPersistentID] = item
	}
	payload, err := json.Marshal(requests)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "osascript", "-l", "JavaScript", "-e", inspectSalvageCutoverScript, string(payload))
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("Music一括プリフライト: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	var live struct {
		Items []SalvageLivePreflightItem `json:"items"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &live); err != nil {
		return fmt.Errorf("Music一括プリフライトJSON: %w", err)
	}
	if len(live.Items) != len(plan.Items) {
		return fmt.Errorf("Music応答件数=%d、期待=%d", len(live.Items), len(plan.Items))
	}

	report := SalvageCutoverPreflightReport{
		SchemaVersion: 1, CreatedAt: time.Now(), ReadOnly: true, RestorePlanJSON: planPath,
		Counts: make(map[string]int), Items: live.Items,
	}
	report.RestorePlanHash, err = sha256File(planPath)
	if err != nil {
		return err
	}
	seenHistorical := make(map[string]bool)
	seenCurrent := make(map[string]string)
	var audits []TrackAudit
	for index := range report.Items {
		item := &report.Items[index]
		expected, ok := planByHistorical[item.HistoricalPersistentID]
		if !ok || seenHistorical[item.HistoricalPersistentID] {
			item.Status = "unsafe_response"
			item.Reason = "履歴Persistent IDが不明または重複"
			report.Counts[item.Status]++
			continue
		}
		seenHistorical[item.HistoricalPersistentID] = true
		item.Status, item.Reason = validateSalvageLivePreflight(*item, expected)
		if item.Status == "ready" {
			if other, exists := seenCurrent[item.ResolvedPersistentID]; exists {
				item.Status = "duplicate_current_id"
				item.Reason = other + "と同じ現在ID"
			} else {
				seenCurrent[item.ResolvedPersistentID] = item.HistoricalPersistentID
			}
		}
		if item.Status == "ready" {
			hash, hashErr := sha256File(expected.TaggedSourcePath)
			if hashErr != nil || !strings.EqualFold(hash, expected.TaggedSourceSHA256) {
				item.Status = "source_changed"
				item.Reason = "タグ付き復元元SHA-256が計画と一致しません"
			}
		}
		report.Counts[item.Status]++
		if item.Status == "ready" {
			audits = append(audits, salvageCutoverTrackAudit(*item, expected, backupRoot))
		}
	}
	sort.Slice(report.Items, func(i, j int) bool {
		return report.Items[i].HistoricalPersistentID < report.Items[j].HistoricalPersistentID
	})
	if err := os.MkdirAll(output, 0o755); err != nil {
		return err
	}
	if err := writeJSONAtomic(filepath.Join(output, "live-preflight.json"), report); err != nil {
		return err
	}
	if err := writeSalvageLivePreflightCSV(filepath.Join(output, "live-preflight.csv"), report.Items); err != nil {
		return err
	}
	if report.Counts["ready"] != 163 {
		fmt.Printf("Music一括プリフライト: ready=%d blocked=%d。削除・追加0件。\n", report.Counts["ready"], 163-report.Counts["ready"])
		fmt.Printf("一覧: %s\n", filepath.Join(output, "live-preflight.csv"))
		return nil
	}

	audit := AuditResult{
		Summary: AuditSummary{
			RunID: filepath.Base(output), StartedAt: report.CreatedAt, FinishedAt: time.Now(), ReadOnly: true,
			MusicTracks: 163, TrackStates: map[string]int{"cloud_only": 163},
			Recommendations: map[string]int{"restore_candidate": 163}, CloudStatuses: map[string]int{"uploaded": 163},
			MetadataErrors: make(map[string]int),
		},
		Config: AuditConfig{MediaRoot: mediaRoot, BackupRoot: backupRoot, OutputDir: output},
		Tracks: audits, InputSHA256: map[string]string{"salvage_restore_plan": report.RestorePlanHash},
	}
	auditPath := filepath.Join(output, "audit.json")
	if err := writeJSONAtomic(auditPath, audit); err != nil {
		return err
	}
	recoveryOutput := filepath.Join(output, "recovery-plan")
	if err := RunRecoveryPlan(ctx, RecoveryPlanConfig{AuditJSON: auditPath, OutputDir: recoveryOutput}); err != nil {
		return err
	}
	fmt.Println("=== salvage本番切替プリフライト（読み取り専用） ===")
	fmt.Println("ready=163 blocked=0、Music・音源・プレイリスト変更=0件")
	fmt.Printf("現在状態: %s\n", filepath.Join(output, "live-preflight.csv"))
	fmt.Printf("互換復旧計画: %s\n", filepath.Join(recoveryOutput, "recovery-plan.json"))
	return nil
}

func salvageTaggedCommonRoot(items []SalvageRestorePlanItem) (string, error) {
	if len(items) == 0 {
		return "", errors.New("復元対象が空です")
	}
	root, err := canonicalExistingDir(filepath.Dir(items[0].TaggedSourcePath))
	if err != nil {
		return "", err
	}
	for _, item := range items {
		path, err := canonicalExistingFile(item.TaggedSourcePath)
		if err != nil {
			return "", err
		}
		if !pathWithin(path, root) {
			return "", fmt.Errorf("タグ付き復元元が共通ルート外です: %s", path)
		}
	}
	return root, nil
}

func validateSalvageLivePreflight(live SalvageLivePreflightItem, expected SalvageRestorePlanItem) (string, string) {
	if live.Status != "resolved" || live.ResolvedPersistentID == "" {
		return live.Status, live.Reason
	}
	if live.Name != expected.Metadata.Name || live.Artist != expected.Metadata.Artist || live.Album != expected.Metadata.Album {
		return "metadata_mismatch", "現在項目と元メタデータが一致しません"
	}
	if normalizeClass(live.ClassName) != "sharedtrack" {
		return "not_shared_track", "class=" + live.ClassName
	}
	if strings.ToLower(strings.TrimSpace(live.CloudStatus)) != "uploaded" {
		return "not_uploaded", "cloud_status=" + live.CloudStatus
	}
	if strings.TrimSpace(live.Location) != "" {
		return "has_local_location", live.Location
	}
	if err := validateSalvageMemberships(expected.PlaylistMembership, live.Memberships); err != nil {
		return "playlist_mismatch", err.Error()
	}
	return "ready", ""
}

func validateSalvageMemberships(expected []PlaylistMembership, live []LivePlaylistSnapshot) error {
	expectedGroups := groupMemberships(expected)
	if len(expectedGroups) != len(live) {
		return fmt.Errorf("所属数 expected=%d live=%d", len(expectedGroups), len(live))
	}
	byID := make(map[string]LivePlaylistSnapshot, len(live))
	for _, membership := range live {
		if membership.Smart || normalizeClass(membership.SpecialKind) != "none" {
			return fmt.Errorf("通常プレイリストではありません: %s", membership.Name)
		}
		if _, exists := byID[membership.PersistentID]; exists {
			return fmt.Errorf("プレイリストID重複: %s", membership.PersistentID)
		}
		byID[membership.PersistentID] = membership
	}
	for _, expectedGroup := range expectedGroups {
		actual, ok := byID[expectedGroup.PersistentID]
		if !ok || actual.Name != expectedGroup.Name || !equalIntSlices(expectedGroup.Positions, actual.TargetPositions) {
			return fmt.Errorf("所属不一致: %s expected=%v", expectedGroup.Name, expectedGroup.Positions)
		}
	}
	return nil
}

func salvageCutoverTrackAudit(live SalvageLivePreflightItem, source SalvageRestorePlanItem, backupRoot string) TrackAudit {
	metadata := source.Metadata
	track := &MusicTrack{
		PersistentID: live.ResolvedPersistentID, Name: metadata.Name, Artist: metadata.Artist,
		AlbumArtist: metadata.AlbumArtist, AlbumRating: metadata.AlbumRating,
		AlbumRatingComputed: metadata.AlbumRatingComputed, ArtworkCount: metadata.ArtworkCount,
		Composer: metadata.Composer, Comment: metadata.Comment, Album: metadata.Album, Genre: metadata.Genre,
		CloudStatus: "uploaded", DurationMS: metadata.DurationMS, DiscNumber: metadata.DiscNumber,
		DiscCount: metadata.DiscCount, TrackNumber: metadata.TrackNumber, TrackCount: metadata.TrackCount,
		Year: metadata.Year, Compilation: metadata.Compilation, PlayCount: metadata.PlayCount,
		PlayDate: metadata.PlayDate, PlayDateUTC: metadata.PlayDateUTC, SkipCount: metadata.SkipCount,
		SkipDate: metadata.SkipDate, ReleaseDate: metadata.ReleaseDate, SortAlbum: metadata.SortAlbum,
		Rating: metadata.Rating, Favorited: metadata.Favorited, DateAdded: metadata.DateAdded,
		DateModified: metadata.DateModified,
	}
	relative := filepath.Join("iTunes Match Salvage Restored", salvagePathComponent(metadata.Artist), salvagePathComponent(metadata.Album), filepath.Base(source.TaggedSourcePath))
	memberships := make([]PlaylistMembership, 0)
	for _, playlist := range live.Memberships {
		for _, position := range playlist.TargetPositions {
			memberships = append(memberships, PlaylistMembership{PlaylistName: playlist.Name, PlaylistPersistentID: playlist.PersistentID, Position: position})
		}
	}
	sort.Slice(memberships, func(i, j int) bool {
		if memberships[i].PlaylistPersistentID != memberships[j].PlaylistPersistentID {
			return memberships[i].PlaylistPersistentID < memberships[j].PlaylistPersistentID
		}
		return memberships[i].Position < memberships[j].Position
	})
	return TrackAudit{
		Track: track, State: "cloud_only", Recommendation: "restore_candidate",
		Reason:     "一時ダウンロード救出音源を全編・SHA-256・AACパケット同一検証済み",
		MediaMatch: MatchResult{Confidence: "none"},
		BackupMatch: MatchResult{Confidence: "high", Best: &MatchCandidate{
			Path: source.TaggedSourcePath, RelativePath: relative, Score: 1000,
			Reasons: "曲名一致; アルバム一致; 再生時間±0ms; 救出SHA-256検証済み; backup_root=" + backupRoot,
		}},
		PlaylistMembership: memberships,
	}
}

func salvagePathComponent(value string) string {
	value = strings.NewReplacer("/", "_", "\\", "_", ":", "_", "\x00", "_", "\n", "_", "\r", "_", "\t", "_").Replace(strings.TrimSpace(value))
	if value == "" {
		return "Unknown"
	}
	runes := []rune(value)
	if len(runes) > 120 {
		return string(runes[:120])
	}
	return value
}

func writeSalvageLivePreflightCSV(path string, items []SalvageLivePreflightItem) error {
	return writeCSVAtomic(path, func(writer *csv.Writer) error {
		if err := writer.Write([]string{"status", "historical_persistent_id", "prior_current_persistent_id", "resolved_persistent_id", "resolve_method", "name", "artist", "album", "class", "cloud_status", "location", "playlist_count", "reason"}); err != nil {
			return err
		}
		for _, item := range items {
			if err := writer.Write([]string{item.Status, item.HistoricalPersistentID, item.PriorCurrentID, item.ResolvedPersistentID, item.ResolveMethod, item.Name, item.Artist, item.Album, item.ClassName, item.CloudStatus, item.Location, strconv.Itoa(len(item.Memberships)), item.Reason}); err != nil {
				return err
			}
		}
		return nil
	})
}
