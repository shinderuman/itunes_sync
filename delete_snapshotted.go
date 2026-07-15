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
	"reflect"
	"strings"
	"time"
)

type DeleteSnapshottedConfig struct {
	SnapshotJSON string
	OutputDir    string
	Execute      bool
}

type DeleteSnapshottedPlan struct {
	SchemaVersion      int                    `json:"schema_version"`
	CreatedAt          time.Time              `json:"created_at"`
	ExecuteRequested   bool                   `json:"execute_requested"`
	SnapshotJSON       string                 `json:"snapshot_json"`
	SnapshotSHA256     string                 `json:"snapshot_sha256"`
	DeleteScript       string                 `json:"delete_script"`
	DeleteScriptSHA256 string                 `json:"delete_script_sha256"`
	PersistentID       string                 `json:"persistent_id"`
	ExpectedName       string                 `json:"expected_name"`
	ExpectedStatus     string                 `json:"expected_status"`
	ExpectedClass      string                 `json:"expected_class"`
	SourcePath         string                 `json:"source_path"`
	SourceSHA256       string                 `json:"source_sha256"`
	Memberships        []DeleteMembershipPlan `json:"memberships"`
	DestructiveAction  string                 `json:"destructive_action"`
	SafetyChecks       []string               `json:"safety_checks"`
}

type DeleteMembershipPlan struct {
	Name            string `json:"name"`
	PersistentID    string `json:"persistent_id"`
	Position        int    `json:"position"`
	TrackCount      int    `json:"track_count"`
	OrderSHA256     string `json:"order_sha256"`
	RecoveryManaged bool   `json:"recovery_managed"`
}

type PostDeletePlaylistResult struct {
	Name            string `json:"name"`
	PersistentID    string `json:"persistent_id"`
	ExpectedCount   int    `json:"expected_count"`
	ActualCount     int    `json:"actual_count"`
	ExpectedSHA256  string `json:"expected_sha256"`
	ActualSHA256    string `json:"actual_sha256"`
	ExactOrderMatch bool   `json:"exact_order_match"`
}

type DeleteSnapshottedResult struct {
	SchemaVersion  int                        `json:"schema_version"`
	StartedAt      time.Time                  `json:"started_at"`
	FinishedAt     time.Time                  `json:"finished_at"`
	Phase          string                     `json:"phase"`
	Error          string                     `json:"error,omitempty"`
	PersistentID   string                     `json:"persistent_id"`
	OldDeleted     bool                       `json:"old_deleted"`
	FinalOldCount  int                        `json:"final_old_count"`
	PlaylistChecks []PostDeletePlaylistResult `json:"playlist_checks,omitempty"`
}

type playlistInspection struct {
	Name               string   `json:"name"`
	PersistentID       string   `json:"persistent_id"`
	Count              int      `json:"count"`
	ParentPersistentID string   `json:"parent_persistent_id,omitempty"`
	Smart              bool     `json:"smart"`
	SpecialKind        string   `json:"special_kind"`
	TrackPersistentIDs []string `json:"track_persistent_ids"`
}

const inspectSpecificPlaylistsScript = `function run(argv) {
  const music = Application("Music");
  const result = [];
  for (let i = 0; i < argv.length; i++) {
    const pid = argv[i];
    const matches = music.userPlaylists.whose({persistentID: pid})();
    const item = {persistent_id: pid, count: matches.length, track_persistent_ids: []};
    if (matches.length === 1) {
      const playlist = matches[0];
      item.name = playlist.name();
      item.smart = playlist.smart();
      item.special_kind = String(playlist.specialKind());
      item.track_persistent_ids = playlist.tracks.persistentID();
      item.parent_persistent_id = "";
      try {
        const parent = playlist.parent();
        if (parent) item.parent_persistent_id = parent.persistentID();
      } catch (_) {}
    }
    result.push(item);
  }
  return JSON.stringify(result);
}`

func RunDeleteSnapshotted(ctx context.Context, cfg DeleteSnapshottedConfig) (returnErr error) {
	snapshotPath, err := canonicalExistingFile(cfg.SnapshotJSON)
	if err != nil {
		return fmt.Errorf("snapshot: %w", err)
	}
	var snapshot TargetRecoverySnapshot
	if err := readJSONFile(snapshotPath, &snapshot); err != nil {
		return err
	}
	if snapshot.SchemaVersion != 1 || !snapshot.ReadOnly || !snapshot.SourceDecodeChecked {
		return errors.New("検証済みの削除前スナップショットではありません")
	}
	output, err := canonicalFuturePath(cfg.OutputDir)
	if err != nil {
		return err
	}
	deleteScript, err := canonicalExistingFile(filepath.Join("scripts", "delete_verified_cloud_track.applescript"))
	if err != nil {
		return fmt.Errorf("delete script: %w", err)
	}
	plan, err := buildDeleteSnapshottedPlan(ctx, snapshotPath, snapshot, deleteScript, cfg.Execute)
	if err != nil {
		return err
	}
	planPath := filepath.Join(output, "delete-plan.json")
	if !cfg.Execute {
		if _, err := os.Stat(output); err == nil {
			return fmt.Errorf("出力先が既に存在します。上書きしません: %s", output)
		} else if !os.IsNotExist(err) {
			return err
		}
		if err := os.MkdirAll(output, 0o755); err != nil {
			return err
		}
		if err := writeJSONAtomic(planPath, plan); err != nil {
			return err
		}
		printDeleteSnapshottedPlan(plan)
		fmt.Println("ドライラン完了: Music、音源、プレイリストへの変更は0件です。")
		fmt.Printf("計画: %s\n", planPath)
		return nil
	}

	var approved DeleteSnapshottedPlan
	if err := readJSONFile(planPath, &approved); err != nil {
		return errors.New("先に同じ--snapshotと--outputでドライランを実行してください")
	}
	if !sameDeleteSnapshottedPlan(approved, *plan) {
		return errors.New("ドライラン後にスナップショット、削除スクリプト、対象曲、音源、またはプレイリストが変化しました。再ドライランが必要です")
	}
	resultPath := filepath.Join(output, "delete-result.json")
	if _, err := os.Stat(resultPath); err == nil {
		return errors.New("削除実行記録が既に存在します。二重実行を拒否します")
	} else if !os.IsNotExist(err) {
		return err
	}
	result := DeleteSnapshottedResult{
		SchemaVersion: 1,
		StartedAt:     time.Now(),
		Phase:         "started",
		PersistentID:  snapshot.Target.PersistentID,
	}
	defer func() {
		result.FinishedAt = time.Now()
		if returnErr != nil {
			result.Error = returnErr.Error()
		}
		if err := writeJSONAtomic(resultPath, result); err != nil && returnErr == nil {
			returnErr = err
		}
	}()
	if err := writeJSONAtomic(resultPath, result); err != nil {
		return err
	}

	args := []string{snapshot.Target.PersistentID, snapshot.Target.Name, "uploaded"}
	for _, membership := range plan.Memberships {
		args = append(args, membership.PersistentID, fmt.Sprintf("%d", membership.Position))
	}
	fmt.Printf("検証済みの壊れたshared trackを1曲だけ削除します: %s (%s)\n", snapshot.Target.Name, snapshot.Target.PersistentID)
	cmdArgs := append([]string{deleteScript}, args...)
	cmd := exec.CommandContext(ctx, "osascript", cmdArgs...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("Musicからの対象曲削除に失敗しました: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	result.OldDeleted = true
	result.Phase = "old_deleted"
	if err := writeJSONAtomic(resultPath, result); err != nil {
		return err
	}

	finalCount, err := waitForTargetAbsent(ctx, snapshot.Target.PersistentID, 30*time.Second)
	if err != nil {
		return err
	}
	result.FinalOldCount = finalCount
	inspections, err := inspectSpecificPlaylists(ctx, playlistIDs(snapshot.Live.Memberships))
	if err != nil {
		return err
	}
	byID := make(map[string]playlistInspection, len(inspections))
	for _, playlist := range inspections {
		byID[playlist.PersistentID] = playlist
	}
	for _, before := range snapshot.Live.Memberships {
		after, ok := byID[before.PersistentID]
		if !ok || after.Count != 1 {
			return fmt.Errorf("削除後の所属プレイリストを一意に取得できません: %s", before.Name)
		}
		if after.Name != before.Name || after.Smart || normalizeClass(after.SpecialKind) != "none" || after.ParentPersistentID != before.ParentPersistentID {
			return fmt.Errorf("削除後にプレイリスト属性が変化しました: %s", before.Name)
		}
		expectedIDs := withoutPersistentID(before.TrackPersistentIDs, snapshot.Target.PersistentID)
		expectedHash := playlistOrderSHA256(expectedIDs)
		actualHash := playlistOrderSHA256(after.TrackPersistentIDs)
		check := PostDeletePlaylistResult{
			Name: before.Name, PersistentID: before.PersistentID,
			ExpectedCount: len(expectedIDs), ActualCount: len(after.TrackPersistentIDs),
			ExpectedSHA256: expectedHash, ActualSHA256: actualHash,
			ExactOrderMatch: reflect.DeepEqual(expectedIDs, after.TrackPersistentIDs),
		}
		result.PlaylistChecks = append(result.PlaylistChecks, check)
		if !check.ExactOrderMatch {
			return fmt.Errorf("削除後のプレイリスト順序が想定と一致しません: %s", before.Name)
		}
	}
	result.Phase = "verified_absent_and_playlists_preserved"
	if err := writeJSONAtomic(resultPath, result); err != nil {
		return err
	}
	fmt.Printf("削除直後検証成功: 旧ID=%s count=0\n", snapshot.Target.PersistentID)
	for _, check := range result.PlaylistChecks {
		fmt.Printf("順序保持: %s 曲数=%d SHA-256=%s\n", check.Name, check.ActualCount, check.ActualSHA256)
	}
	return nil
}

func buildDeleteSnapshottedPlan(ctx context.Context, snapshotPath string, snapshot TargetRecoverySnapshot, deleteScript string, execute bool) (*DeleteSnapshottedPlan, error) {
	snapshotHash, err := sha256File(snapshotPath)
	if err != nil {
		return nil, err
	}
	if hash, err := sha256File(snapshot.SourcePath); err != nil {
		return nil, err
	} else if hash != snapshot.SourceSHA256 {
		return nil, errors.New("復元元音源のSHA-256がスナップショット後に変化しました")
	}
	if err := verifyAudioDecode(ctx, snapshot.SourcePath); err != nil {
		return nil, fmt.Errorf("復元元音源の再デコード検証: %w", err)
	}
	live, err := inspectTargetAndPlaylists(ctx, snapshot.Target.PersistentID)
	if err != nil {
		return nil, err
	}
	normalizeLiveMemberships(&live)
	if err := validateLiveTarget(snapshot.Target, live); err != nil {
		return nil, err
	}
	if !sameLiveTargetSnapshot(snapshot.Live, live) {
		return nil, errors.New("Musicの対象曲または所属プレイリスト全順序が削除前スナップショットから変化しました")
	}
	scriptHash, err := sha256File(deleteScript)
	if err != nil {
		return nil, err
	}
	plan := &DeleteSnapshottedPlan{
		SchemaVersion: 1, CreatedAt: time.Now(), ExecuteRequested: execute,
		SnapshotJSON: snapshotPath, SnapshotSHA256: snapshotHash,
		DeleteScript: deleteScript, DeleteScriptSHA256: scriptHash,
		PersistentID: snapshot.Target.PersistentID, ExpectedName: snapshot.Target.Name,
		ExpectedStatus: "uploaded", ExpectedClass: "sharedTrack",
		SourcePath: snapshot.SourcePath, SourceSHA256: snapshot.SourceSHA256,
		DestructiveAction: "スナップショットと完全一致する壊れたuploaded shared trackをMusicライブラリから1曲だけ削除する",
		SafetyChecks: []string{
			"対象は一意なshared trackでクラウド状態uploaded、ローカル場所なし",
			"復元元音源のSHA-256一致と全編デコード成功",
			"全通常プレイリスト所属・位置・全Persistent ID順序がスナップショットと一致",
			"削除後は旧ID 0件と、対象だけを除いた全プレイリスト順序を照合",
		},
	}
	for _, playlist := range snapshot.Live.Memberships {
		if len(playlist.TargetPositions) != 1 {
			return nil, fmt.Errorf("1プレイリスト内で対象が複数回出現する曲はこのコマンドでは削除しません: %s positions=%v", playlist.Name, playlist.TargetPositions)
		}
		plan.Memberships = append(plan.Memberships, DeleteMembershipPlan{
			Name: playlist.Name, PersistentID: playlist.PersistentID, Position: playlist.TargetPositions[0],
			TrackCount: playlist.TrackCount, OrderSHA256: playlist.OrderSHA256, RecoveryManaged: playlist.RecoveryManaged,
		})
	}
	return plan, nil
}

func sameLiveTargetSnapshot(a, b LiveTargetSnapshot) bool {
	return a.PersistentID == b.PersistentID && a.Count == b.Count && a.Name == b.Name && a.Artist == b.Artist &&
		a.Album == b.Album && normalizeClass(a.ClassName) == normalizeClass(b.ClassName) &&
		strings.EqualFold(strings.TrimSpace(a.CloudStatus), strings.TrimSpace(b.CloudStatus)) && a.Location == b.Location &&
		sameLiveMemberships(a.Memberships, b.Memberships)
}

func sameLiveMemberships(a, b []LivePlaylistSnapshot) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !reflect.DeepEqual(a[i], b[i]) {
			return false
		}
	}
	return true
}

func sameDeleteSnapshottedPlan(a, b DeleteSnapshottedPlan) bool {
	return a.SchemaVersion == b.SchemaVersion && a.SnapshotJSON == b.SnapshotJSON && a.SnapshotSHA256 == b.SnapshotSHA256 &&
		a.DeleteScript == b.DeleteScript && a.DeleteScriptSHA256 == b.DeleteScriptSHA256 && a.PersistentID == b.PersistentID &&
		a.ExpectedName == b.ExpectedName && a.ExpectedStatus == b.ExpectedStatus && a.ExpectedClass == b.ExpectedClass &&
		a.SourcePath == b.SourcePath && a.SourceSHA256 == b.SourceSHA256 && reflect.DeepEqual(a.Memberships, b.Memberships)
}

func waitForTargetAbsent(ctx context.Context, persistentID string, timeout time.Duration) (int, error) {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	lastCount := -1
	for {
		live, err := inspectTargetAndPlaylists(ctx, persistentID)
		if err == nil {
			lastCount = live.Count
			if live.Count == 0 {
				return 0, nil
			}
		}
		select {
		case <-ctx.Done():
			return lastCount, ctx.Err()
		case <-deadline.C:
			return lastCount, fmt.Errorf("旧IDが30秒以内に0件になりません: count=%d", lastCount)
		case <-ticker.C:
		}
	}
}

func inspectSpecificPlaylists(ctx context.Context, persistentIDs []string) ([]playlistInspection, error) {
	args := []string{"-l", "JavaScript", "-e", inspectSpecificPlaylistsScript}
	args = append(args, persistentIDs...)
	cmd := exec.CommandContext(ctx, "osascript", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("Musicプレイリスト再読み取りに失敗しました: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	var result []playlistInspection
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		return nil, err
	}
	return result, nil
}

func playlistIDs(playlists []LivePlaylistSnapshot) []string {
	ids := make([]string, 0, len(playlists))
	for _, playlist := range playlists {
		ids = append(ids, playlist.PersistentID)
	}
	return ids
}

func withoutPersistentID(ids []string, persistentID string) []string {
	result := make([]string, 0, len(ids))
	for _, id := range ids {
		if id != persistentID {
			result = append(result, id)
		}
	}
	return result
}

func equalStringSlices(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func printDeleteSnapshottedPlan(plan *DeleteSnapshottedPlan) {
	fmt.Println("=== スナップショット済み1曲の削除計画 ===")
	fmt.Printf("削除対象: %s / %s (%s, %s)\n", plan.ExpectedName, plan.PersistentID, plan.ExpectedClass, plan.ExpectedStatus)
	fmt.Printf("復元元: %s\n", plan.SourcePath)
	fmt.Printf("復元元SHA-256: %s\n", plan.SourceSHA256)
	for _, membership := range plan.Memberships {
		role := "正式"
		if !membership.RecoveryManaged {
			role = "Codex保全用"
		}
		fmt.Printf("所属: %s [%s] 位置=%d 曲数=%d 順序SHA-256=%s\n", membership.Name, role, membership.Position, membership.TrackCount, membership.OrderSHA256)
	}
}
