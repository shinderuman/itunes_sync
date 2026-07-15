package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type TargetSnapshotConfig struct {
	RecoveryPlanJSON string
	PersistentID     string
	OutputDir        string
}

type LiveTargetSnapshot struct {
	PersistentID string                 `json:"persistent_id"`
	Count        int                    `json:"count"`
	Name         string                 `json:"name,omitempty"`
	Artist       string                 `json:"artist,omitempty"`
	Album        string                 `json:"album,omitempty"`
	ClassName    string                 `json:"class_name,omitempty"`
	CloudStatus  string                 `json:"cloud_status,omitempty"`
	Location     string                 `json:"location,omitempty"`
	Memberships  []LivePlaylistSnapshot `json:"memberships,omitempty"`
}

type LivePlaylistSnapshot struct {
	Name               string   `json:"name"`
	PersistentID       string   `json:"persistent_id"`
	ParentPersistentID string   `json:"parent_persistent_id,omitempty"`
	Smart              bool     `json:"smart"`
	SpecialKind        string   `json:"special_kind"`
	TrackCount         int      `json:"track_count"`
	TargetPositions    []int    `json:"target_positions"`
	TrackPersistentIDs []string `json:"track_persistent_ids"`
	OrderSHA256        string   `json:"order_sha256"`
	RecoveryManaged    bool     `json:"recovery_managed"`
}

type TargetRecoverySnapshot struct {
	SchemaVersion       int                `json:"schema_version"`
	CreatedAt           time.Time          `json:"created_at"`
	ReadOnly            bool               `json:"read_only"`
	RecoveryPlanJSON    string             `json:"recovery_plan_json"`
	RecoveryPlanSHA256  string             `json:"recovery_plan_sha256"`
	Target              RecoveryPlanTrack  `json:"target"`
	SourcePath          string             `json:"source_path"`
	SourceSHA256        string             `json:"source_sha256"`
	SourceDecodeChecked bool               `json:"source_decode_checked"`
	Live                LiveTargetSnapshot `json:"live"`
	SafetyNotes         []string           `json:"safety_notes"`
}

const inspectTargetAndPlaylistsScript = `function run(argv) {
  const targetPID = argv[0];
  const music = Application("Music");
  const library = music.libraryPlaylists[0];
  const matches = library.tracks.whose({persistentID: targetPID})();
  const result = {persistent_id: targetPID, count: matches.length, memberships: []};
  if (matches.length !== 1) return JSON.stringify(result);
  const track = matches[0];
  result.name = track.name();
  result.artist = track.artist();
  result.album = track.album();
  result.class_name = String(track.class());
  result.cloud_status = String(track.cloudStatus());
  result.location = "";
  try {
    const location = track.location();
    result.location = location ? String(location) : "";
  } catch (_) {}

  const playlists = music.userPlaylists();
  for (let i = 0; i < playlists.length; i++) {
    const playlist = playlists[i];
    let smart = true;
    let specialKind = "unknown";
    try {
      smart = playlist.smart();
      specialKind = String(playlist.specialKind());
    } catch (_) {
      continue;
    }
    if (smart || specialKind !== "none") continue;
    let ids;
    try {
      ids = playlist.tracks.persistentID();
    } catch (_) {
      continue;
    }
    const positions = [];
    for (let j = 0; j < ids.length; j++) {
      if (ids[j] === targetPID) positions.push(j + 1);
    }
    if (positions.length === 0) continue;
    let parentPID = "";
    try {
      const parent = playlist.parent();
      if (parent) parentPID = parent.persistentID();
    } catch (_) {}
    result.memberships.push({
      name: playlist.name(),
      persistent_id: playlist.persistentID(),
      parent_persistent_id: parentPID,
      smart: smart,
      special_kind: specialKind,
      track_count: ids.length,
      target_positions: positions,
      track_persistent_ids: ids
    });
  }
  return JSON.stringify(result);
}`

func RunTargetSnapshot(ctx context.Context, cfg TargetSnapshotConfig) error {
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
	target, err := findSnapshotTarget(plan, strings.TrimSpace(cfg.PersistentID))
	if err != nil {
		return err
	}
	if target.Action != "restore_uploaded_from_local" {
		return fmt.Errorf("自動削除前スナップショット対象ではありません: action=%s", target.Action)
	}
	if target.SourceConfidence != "high" || strings.TrimSpace(target.SourcePath) == "" {
		return fmt.Errorf("厳密なローカル復元元ではありません: confidence=%s", target.SourceConfidence)
	}
	sourcePath, err := canonicalExistingFile(target.SourcePath)
	if err != nil {
		return fmt.Errorf("source: %w", err)
	}
	sourceHash, err := sha256File(sourcePath)
	if err != nil {
		return err
	}
	fmt.Println("復元元音源を全編デコード検証しています...")
	if err := verifyAudioDecode(ctx, sourcePath); err != nil {
		return fmt.Errorf("復元元音源の全編デコード検証: %w", err)
	}

	live, err := inspectTargetAndPlaylists(ctx, target.PersistentID)
	if err != nil {
		return err
	}
	if err := validateLiveTarget(target, live); err != nil {
		return err
	}
	normalizeLiveMemberships(&live)
	if err := validateMemberships(target.PlaylistMembership, live.Memberships); err != nil {
		return err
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
	planHash, err := sha256File(planPath)
	if err != nil {
		return err
	}
	snapshot := TargetRecoverySnapshot{
		SchemaVersion:       1,
		CreatedAt:           time.Now(),
		ReadOnly:            true,
		RecoveryPlanJSON:    planPath,
		RecoveryPlanSHA256:  planHash,
		Target:              target,
		SourcePath:          sourcePath,
		SourceSHA256:        sourceHash,
		SourceDecodeChecked: true,
		Live:                live,
		SafetyNotes: []string{
			"このコマンドはMusic、音源、プレイリストを変更しない",
			"削除実行前に曲状態・全所属・各プレイリストの全順序を再照合する",
			"復元前・保持プレイリストも削除前所属として検証するが、正式プレイリスト昇格対象にはしない",
		},
	}
	path := filepath.Join(output, "target-snapshot.json")
	if err := writeJSONAtomic(path, snapshot); err != nil {
		return err
	}
	fmt.Println("=== 削除前対象スナップショット（読み取り専用） ===")
	fmt.Printf("対象: %s / %s (%s)\n", target.Name, target.Artist, target.PersistentID)
	fmt.Printf("復元元SHA-256: %s\n", sourceHash)
	for _, playlist := range live.Memberships {
		role := "正式"
		if !playlist.RecoveryManaged {
			role = "Codex保全用"
		}
		fmt.Printf("所属: %s [%s] 位置=%v 曲数=%d 順序SHA-256=%s\n", playlist.Name, role, playlist.TargetPositions, playlist.TrackCount, playlist.OrderSHA256)
	}
	fmt.Println("変更: 0件")
	fmt.Printf("記録: %s\n", path)
	return nil
}

func findSnapshotTarget(plan RecoveryPlan, persistentID string) (RecoveryPlanTrack, error) {
	var found []RecoveryPlanTrack
	for _, track := range plan.Tracks {
		if track.PersistentID == persistentID {
			found = append(found, track)
		}
	}
	if len(found) != 1 {
		return RecoveryPlanTrack{}, fmt.Errorf("計画内の対象曲が一意ではありません: %s count=%d", persistentID, len(found))
	}
	return found[0], nil
}

func inspectTargetAndPlaylists(ctx context.Context, persistentID string) (LiveTargetSnapshot, error) {
	cmd := exec.CommandContext(ctx, "osascript", "-l", "JavaScript", "-e", inspectTargetAndPlaylistsScript, persistentID)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return LiveTargetSnapshot{}, fmt.Errorf("Music対象状態の読み取りに失敗しました: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	var snapshot LiveTargetSnapshot
	if err := json.Unmarshal(stdout.Bytes(), &snapshot); err != nil {
		return LiveTargetSnapshot{}, fmt.Errorf("Music対象状態JSON: %w", err)
	}
	return snapshot, nil
}

func validateLiveTarget(target RecoveryPlanTrack, live LiveTargetSnapshot) error {
	if live.Count != 1 {
		return fmt.Errorf("Music上の対象曲が一意ではありません: count=%d", live.Count)
	}
	if normalizeClass(live.ClassName) != "sharedtrack" {
		return fmt.Errorf("削除候補はshared trackではありません: class=%s", live.ClassName)
	}
	if strings.ToLower(strings.TrimSpace(live.CloudStatus)) != "uploaded" {
		return fmt.Errorf("削除候補のクラウド状態がuploadedではありません: %s", live.CloudStatus)
	}
	if strings.TrimSpace(live.Location) != "" {
		return fmt.Errorf("削除候補にローカル場所があります。削除しません: %s", live.Location)
	}
	if live.Name != target.Name || live.Artist != target.Artist || live.Album != target.Album {
		return fmt.Errorf("Music上のメタデータが計画時から変化しました: name=%q artist=%q album=%q", live.Name, live.Artist, live.Album)
	}
	return nil
}

func validateMemberships(expected []PlaylistMembership, live []LivePlaylistSnapshot) error {
	expectedGroups := groupMemberships(expected)
	if len(expectedGroups) != len(live) {
		return fmt.Errorf("通常プレイリスト所属数が計画時から変化しました: expected=%d live=%d", len(expectedGroups), len(live))
	}
	byID := make(map[string]LivePlaylistSnapshot, len(live))
	for _, playlist := range live {
		if playlist.Smart || normalizeClass(playlist.SpecialKind) != "none" {
			return fmt.Errorf("通常プレイリスト以外の所属を自動処理しません: %s", playlist.Name)
		}
		if playlist.TrackCount != len(playlist.TrackPersistentIDs) {
			return fmt.Errorf("プレイリスト読み取り中に曲数が変化しました: %s", playlist.Name)
		}
		if _, exists := byID[playlist.PersistentID]; exists {
			return fmt.Errorf("同じプレイリストIDが重複しています: %s", playlist.PersistentID)
		}
		byID[playlist.PersistentID] = playlist
	}
	for _, group := range expectedGroups {
		playlist, ok := byID[group.PersistentID]
		if !ok {
			return fmt.Errorf("計画時の所属プレイリストが見つかりません: %s (%s)", group.Name, group.PersistentID)
		}
		if playlist.Name != group.Name {
			return fmt.Errorf("所属プレイリスト名が変化しました: expected=%q live=%q", group.Name, playlist.Name)
		}
		if !equalIntSlices(group.Positions, playlist.TargetPositions) {
			return fmt.Errorf("所属位置が変化しました: %s expected=%v live=%v", group.Name, group.Positions, playlist.TargetPositions)
		}
	}
	return nil
}

func isRecoveryHoldingPlaylist(name string) bool {
	return strings.Contains(name, "（復元前・保持") || strings.HasPrefix(name, "itunes_sync ")
}

func normalizeLiveMemberships(live *LiveTargetSnapshot) {
	for i := range live.Memberships {
		live.Memberships[i].OrderSHA256 = playlistOrderSHA256(live.Memberships[i].TrackPersistentIDs)
		live.Memberships[i].RecoveryManaged = !isRecoveryHoldingPlaylist(live.Memberships[i].Name)
	}
	sort.Slice(live.Memberships, func(i, j int) bool {
		return live.Memberships[i].PersistentID < live.Memberships[j].PersistentID
	})
}

func playlistOrderSHA256(ids []string) string {
	hash := sha256.New()
	for _, id := range ids {
		hash.Write([]byte(id))
		hash.Write([]byte{0})
	}
	return hex.EncodeToString(hash.Sum(nil))
}
