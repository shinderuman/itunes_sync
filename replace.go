package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const inspectTrackPairScript = `function run(argv) {
  const music = Application("Music");
  const library = music.libraryPlaylists[0];
  function inspect(pid) {
    const matches = library.tracks.whose({persistentID: pid})();
    const value = { persistent_id: pid, count: matches.length };
    if (matches.length !== 1) return value;
    const track = matches[0];
    value.database_id = track.databaseID();
    value.class_name = String(track.class());
    value.cloud_status = String(track.cloudStatus());
    value.location = "";
    value.location_error = "";
    try {
      const location = track.location();
      value.location = location ? String(location) : "";
    } catch (error) {
      value.location_error = String(error);
    }
    return value;
  }
  return JSON.stringify({old_track: inspect(argv[0]), new_track: inspect(argv[1])});
}`

const inspectPlaylistPairScript = `function run(argv) {
  const music = Application("Music");
  const matches = music.userPlaylists.whose({persistentID: argv[0]})();
  if (matches.length !== 1) throw new Error("playlist count=" + matches.length);
  const playlist = matches[0];
  const ids = playlist.tracks.persistentID();
  const oldPositions = [];
  const newPositions = [];
  for (let i = 0; i < ids.length; i++) {
    if (ids[i] === argv[1]) oldPositions.push(i + 1);
    if (ids[i] === argv[2]) newPositions.push(i + 1);
  }
  return JSON.stringify({
    name: playlist.name(),
    persistent_id: playlist.persistentID(),
    track_count: ids.length,
    old_positions: oldPositions,
    new_positions: newPositions,
    smart: playlist.smart(),
    special_kind: String(playlist.specialKind())
  });
}`

const deleteOldSharedTrackScript = `on run argv
	set oldPID to item 1 of argv
	set newPID to item 2 of argv
	tell application "Music"
		set oldMatches to every track of library playlist 1 whose persistent ID is my oldPID
		if (count of oldMatches) is not 1 then error "元曲を一意に取得できません"
		set oldTrack to item 1 of oldMatches
		if (class of oldTrack) is not shared track then error "元曲はshared trackではありません"
		set newMatches to every track of library playlist 1 whose persistent ID is my newPID
		if (count of newMatches) is not 1 then error "ローカル追加曲を一意に取得できません"
		set newTrack to item 1 of newMatches
		if (class of newTrack) is not file track then error "追加曲はfile trackではありません"
		set newLocation to get location of newTrack
		delete oldTrack
		return "deleted" & tab & (POSIX path of newLocation)
	end tell
end run`

const appendTrackToPlaylistScript = `on run argv
	set newPID to item 1 of argv
	set playlistPID to item 2 of argv
	set addCount to (item 3 of argv) as integer
	tell application "Music"
		set newMatches to every file track of library playlist 1 whose persistent ID is my newPID
		if (count of newMatches) is not 1 then error "ローカル追加曲を一意に取得できません"
		set newTrack to item 1 of newMatches
		set playlistMatches to every user playlist whose persistent ID is my playlistPID
		if (count of playlistMatches) is not 1 then error "プレイリストを一意に取得できません"
		set targetPlaylist to item 1 of playlistMatches
		repeat addCount times
			duplicate newTrack to targetPlaylist
		end repeat
		return persistent ID of targetPlaylist
	end tell
end run`

type liveTrackInfo struct {
	PersistentID  string `json:"persistent_id"`
	Count         int    `json:"count"`
	DatabaseID    int64  `json:"database_id"`
	ClassName     string `json:"class_name"`
	CloudStatus   string `json:"cloud_status"`
	Location      string `json:"location"`
	LocationError string `json:"location_error"`
}

type liveTrackPair struct {
	Old liveTrackInfo `json:"old_track"`
	New liveTrackInfo `json:"new_track"`
}

type livePlaylistPair struct {
	Name         string `json:"name"`
	PersistentID string `json:"persistent_id"`
	TrackCount   int    `json:"track_count"`
	OldPositions []int  `json:"old_positions"`
	NewPositions []int  `json:"new_positions"`
	Smart        bool   `json:"smart"`
	SpecialKind  string `json:"special_kind"`
}

func RunReplaceStaged(ctx context.Context, cfg ReplaceStagedConfig) (returnErr error) {
	runDir, err := canonicalExistingDir(cfg.RunDir)
	if err != nil {
		return fmt.Errorf("run: %w", err)
	}
	plan, stagePlan, stageResult, err := buildReplaceStagedPlan(ctx, runDir, cfg.Execute)
	if err != nil {
		return err
	}
	dryPlanPath := filepath.Join(runDir, "replace-plan.json")
	if !cfg.Execute {
		if err := writeJSONAtomic(dryPlanPath, plan); err != nil {
			return err
		}
		printReplacePlan(plan)
		fmt.Println("ドライラン完了: Music、音源、プレイリストへの変更は0件です。")
		fmt.Printf("計画: %s\n", dryPlanPath)
		return nil
	}

	var approvedPlan ReplaceStagedPlan
	if err := readJSONFile(dryPlanPath, &approvedPlan); err != nil {
		return errors.New("先に --execute-delete-old なしでドライランを実行してください")
	}
	if !sameReplacementPlan(approvedPlan, *plan) {
		return errors.New("ドライラン後に対象曲・音源・プレイリスト状態が変化しました。再ドライランが必要です")
	}
	plan.ExecuteRequested = true
	if err := writeJSONAtomic(filepath.Join(runDir, "replace-execution-plan.json"), plan); err != nil {
		return err
	}
	resultPath := filepath.Join(runDir, "replace-result.json")
	result := ReplaceStagedResult{
		SchemaVersion:   1,
		StartedAt:       time.Now(),
		Phase:           "started",
		OldPersistentID: plan.OldPersistentID,
		NewPersistentID: plan.NewPersistentID,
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

	fmt.Printf("壊れたshared trackを1曲だけ削除します: %s\n", stagePlan.OldTrack.Name)
	if err := deleteOldSharedTrack(ctx, plan.OldPersistentID, plan.NewPersistentID); err != nil {
		return err
	}
	result.OldDeleted = true
	result.Phase = "old_deleted"
	if err := writeJSONAtomic(resultPath, result); err != nil {
		return err
	}

	pair, err := waitForReplacementPair(ctx, plan.OldPersistentID, plan.NewPersistentID, 30*time.Second)
	if err != nil {
		return err
	}
	if pair.Old.Count != 0 || pair.New.Count != 1 {
		return fmt.Errorf("削除後の曲数が想定外です: old=%d new=%d", pair.Old.Count, pair.New.Count)
	}
	location, err := canonicalExistingFile(pair.New.Location)
	if err != nil {
		return fmt.Errorf("削除後のローカル曲: %w", err)
	}
	hash, err := sha256File(location)
	if err != nil {
		return err
	}
	if hash != stagePlan.SourceSHA256 || hash != stageResult.NewLocationSHA256 {
		return errors.New("削除後のローカル曲SHA-256が事前記録と一致しません")
	}
	if err := verifyAudioDecode(ctx, location); err != nil {
		return fmt.Errorf("削除後のローカル曲デコード検証: %w", err)
	}
	result.NewTrackStillPresent = true
	result.NewLocation = location
	result.NewLocationSHA256 = hash
	result.NewDecodeChecked = true
	result.NewCloudStatus = pair.New.CloudStatus
	result.Phase = "local_track_verified_after_delete"
	if err := writeJSONAtomic(resultPath, result); err != nil {
		return err
	}

	for _, playlistPlan := range plan.Playlists {
		live, err := inspectPlaylistPair(ctx, playlistPlan.PersistentID, plan.OldPersistentID, plan.NewPersistentID)
		if err != nil {
			return err
		}
		if len(live.OldPositions) != 0 {
			return fmt.Errorf("削除済み元曲がプレイリスト%sに残っています", playlistPlan.Name)
		}
		missing := playlistPlan.ReplacementCount - len(live.NewPositions)
		if missing < 0 {
			return fmt.Errorf("プレイリスト%sに追加曲が想定より多くあります", playlistPlan.Name)
		}
		if missing > 0 {
			fmt.Printf("プレイリストへローカル曲を%d件追加: %s\n", missing, playlistPlan.Name)
			if err := appendTrackToPlaylist(ctx, plan.NewPersistentID, playlistPlan.PersistentID, missing); err != nil {
				return err
			}
		}
	}

	for _, playlistPlan := range plan.Playlists {
		live, err := inspectPlaylistPair(ctx, playlistPlan.PersistentID, plan.OldPersistentID, plan.NewPersistentID)
		if err != nil {
			return err
		}
		valid := len(live.OldPositions) == 0 && len(live.NewPositions) == playlistPlan.ReplacementCount
		exact := equalIntSlices(live.NewPositions, playlistPlan.OriginalPositions)
		result.PlaylistResults = append(result.PlaylistResults, PlaylistReplacementResult{
			Name:                  playlistPlan.Name,
			PersistentID:          playlistPlan.PersistentID,
			OriginalPositions:     playlistPlan.OriginalPositions,
			FinalOldPositions:     live.OldPositions,
			FinalNewPositions:     live.NewPositions,
			FinalTrackCount:       live.TrackCount,
			PlaybackDataValid:     valid,
			ExactPositionRestored: exact,
		})
		if !valid {
			return fmt.Errorf("プレイリスト%sの置換確認に失敗しました", playlistPlan.Name)
		}
		if !exact {
			result.ExactOrderWorkPending = true
		}
	}
	result.Phase = "playlists_relinked_pending_cloud_settle"
	fmt.Println("1曲の置換とプレイリスト再接続をMusicへ要求しました。")
	fmt.Println("これは即時確認です。クラウド更新完了後の再監査までは最終成功扱いにしません。")
	if result.ExactOrderWorkPending {
		fmt.Println("再生可能な参照は復元済みですが、元の位置への並べ直しは後続処理で行います。")
	}
	return nil
}

func buildReplaceStagedPlan(ctx context.Context, runDir string, execute bool) (*ReplaceStagedPlan, *StageRestorePlan, *StageRestoreResult, error) {
	stagePlanPath := filepath.Join(runDir, "restore-plan.json")
	stageResultPath := filepath.Join(runDir, "restore-result.json")
	var stagePlan StageRestorePlan
	if err := readJSONFile(stagePlanPath, &stagePlan); err != nil {
		return nil, nil, nil, err
	}
	var stageResult StageRestoreResult
	if err := readJSONFile(stageResultPath, &stageResult); err != nil {
		return nil, nil, nil, err
	}
	if stagePlan.OldTrack == nil || stageResult.Phase != "verified" || !stageResult.NewDecodeChecked {
		return nil, nil, nil, errors.New("stage-restoreのローカル曲検証が完了していません")
	}
	if stagePlan.SourceSHA256 == "" || stagePlan.SourceSHA256 != stageResult.NewLocationSHA256 {
		return nil, nil, nil, errors.New("ステージ計画とMusic追加後のSHA-256が一致しません")
	}
	pair, err := inspectTrackPair(ctx, stagePlan.OldTrack.PersistentID, stageResult.NewPersistentID)
	if err != nil {
		return nil, nil, nil, err
	}
	if pair.Old.Count != 1 || normalizeClass(pair.Old.ClassName) != "sharedtrack" {
		return nil, nil, nil, fmt.Errorf("元曲が一意なshared trackではありません: count=%d class=%s", pair.Old.Count, pair.Old.ClassName)
	}
	if pair.Old.Location != "" {
		return nil, nil, nil, errors.New("元曲にローカル場所があるため自動削除しません")
	}
	if pair.New.Count != 1 || normalizeClass(pair.New.ClassName) != "filetrack" {
		return nil, nil, nil, fmt.Errorf("追加曲が一意なfile trackではありません: count=%d class=%s", pair.New.Count, pair.New.ClassName)
	}
	location, err := canonicalExistingFile(pair.New.Location)
	if err != nil {
		return nil, nil, nil, err
	}
	hash, err := sha256File(location)
	if err != nil {
		return nil, nil, nil, err
	}
	if hash != stagePlan.SourceSHA256 {
		return nil, nil, nil, errors.New("現在のローカル曲SHA-256がステージ計画と一致しません")
	}
	if err := verifyAudioDecode(ctx, location); err != nil {
		return nil, nil, nil, err
	}

	memberships := groupMemberships(stagePlan.OldMemberships)
	playlistPlans := make([]PlaylistReplacementPlan, 0, len(memberships))
	for _, membership := range memberships {
		live, err := inspectPlaylistPair(ctx, membership.PersistentID, stagePlan.OldTrack.PersistentID, stageResult.NewPersistentID)
		if err != nil {
			return nil, nil, nil, err
		}
		if live.Smart || normalizeClass(live.SpecialKind) != "none" {
			return nil, nil, nil, fmt.Errorf("スマートまたは特殊プレイリストは自動変更しません: %s", live.Name)
		}
		originalCount := live.TrackCount + len(membership.Positions) - len(live.OldPositions) - len(live.NewPositions)
		playlistPlans = append(playlistPlans, PlaylistReplacementPlan{
			Name:                 live.Name,
			PersistentID:         live.PersistentID,
			OriginalTrackCount:   originalCount,
			CurrentTrackCount:    live.TrackCount,
			OriginalPositions:    membership.Positions,
			CurrentOldPositions:  live.OldPositions,
			CurrentNewPositions:  live.NewPositions,
			ReplacementCount:     len(membership.Positions),
			ExpectedFinalCount:   originalCount,
			ExactPositionPending: !equalIntSlices(live.NewPositions, membership.Positions),
		})
	}
	stagePlanHash, err := sha256File(stagePlanPath)
	if err != nil {
		return nil, nil, nil, err
	}
	stageResultHash, err := sha256File(stageResultPath)
	if err != nil {
		return nil, nil, nil, err
	}
	plan := &ReplaceStagedPlan{
		SchemaVersion:       1,
		CreatedAt:           time.Now(),
		ExecuteRequested:    execute,
		StageRunDir:         runDir,
		StagePlanSHA256:     stagePlanHash,
		StageResultSHA256:   stageResultHash,
		OldPersistentID:     stagePlan.OldTrack.PersistentID,
		OldClass:            pair.Old.ClassName,
		OldCloudStatus:      pair.Old.CloudStatus,
		NewPersistentID:     stageResult.NewPersistentID,
		NewClass:            pair.New.ClassName,
		NewCloudStatus:      pair.New.CloudStatus,
		NewLocation:         location,
		ExpectedSHA256:      hash,
		Playlists:           playlistPlans,
		DestructiveAction:   "元の壊れたshared trackをMusicライブラリから1曲だけ削除する",
		NonDestructiveSteps: []string{"新しいfile trackと音源ファイルは削除しない", "音源ファイルは移動しない", "事前監査の所属回数だけ通常プレイリストへ追加する", "追加後にPersistent IDとローカル音源を再検証する"},
	}
	return plan, &stagePlan, &stageResult, nil
}

type groupedMembership struct {
	Name         string
	PersistentID string
	Positions    []int
}

func groupMemberships(memberships []PlaylistMembership) []groupedMembership {
	byID := make(map[string]*groupedMembership)
	for _, membership := range memberships {
		group := byID[membership.PlaylistPersistentID]
		if group == nil {
			group = &groupedMembership{Name: membership.PlaylistName, PersistentID: membership.PlaylistPersistentID}
			byID[membership.PlaylistPersistentID] = group
		}
		group.Positions = append(group.Positions, membership.Position)
	}
	result := make([]groupedMembership, 0, len(byID))
	for _, group := range byID {
		sort.Ints(group.Positions)
		result = append(result, *group)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].PersistentID < result[j].PersistentID })
	return result
}

func inspectTrackPair(ctx context.Context, oldPID, newPID string) (liveTrackPair, error) {
	cmd := exec.CommandContext(ctx, "osascript", "-l", "JavaScript", "-e", inspectTrackPairScript, oldPID, newPID)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return liveTrackPair{}, fmt.Errorf("Music曲状態の読み取りに失敗しました: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	var pair liveTrackPair
	if err := json.Unmarshal(stdout.Bytes(), &pair); err != nil {
		return liveTrackPair{}, err
	}
	return pair, nil
}

func inspectPlaylistPair(ctx context.Context, playlistPID, oldPID, newPID string) (livePlaylistPair, error) {
	cmd := exec.CommandContext(ctx, "osascript", "-l", "JavaScript", "-e", inspectPlaylistPairScript, playlistPID, oldPID, newPID)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return livePlaylistPair{}, fmt.Errorf("プレイリスト状態の読み取りに失敗しました: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	var playlist livePlaylistPair
	if err := json.Unmarshal(stdout.Bytes(), &playlist); err != nil {
		return livePlaylistPair{}, err
	}
	return playlist, nil
}

func deleteOldSharedTrack(ctx context.Context, oldPID, newPID string) error {
	cmd := exec.CommandContext(ctx, "osascript", "-e", deleteOldSharedTrackScript, oldPID, newPID)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("元shared trackの削除に失敗しました: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func appendTrackToPlaylist(ctx context.Context, newPID, playlistPID string, count int) error {
	cmd := exec.CommandContext(ctx, "osascript", "-e", appendTrackToPlaylistScript, newPID, playlistPID, fmt.Sprintf("%d", count))
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("プレイリストへの追加に失敗しました: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func waitForReplacementPair(ctx context.Context, oldPID, newPID string, timeout time.Duration) (liveTrackPair, error) {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	var last liveTrackPair
	var lastErr error
	for {
		last, lastErr = inspectTrackPair(ctx, oldPID, newPID)
		if lastErr == nil && last.Old.Count == 0 && last.New.Count == 1 && last.New.Location != "" {
			return last, nil
		}
		select {
		case <-ctx.Done():
			return liveTrackPair{}, ctx.Err()
		case <-deadline.C:
			if lastErr != nil {
				return liveTrackPair{}, lastErr
			}
			return last, fmt.Errorf("削除後のMusic状態が30秒以内に安定しません: old=%d new=%d", last.Old.Count, last.New.Count)
		case <-ticker.C:
		}
	}
}

func sameReplacementPlan(a, b ReplaceStagedPlan) bool {
	if a.SchemaVersion != b.SchemaVersion || a.OldPersistentID != b.OldPersistentID || a.NewPersistentID != b.NewPersistentID ||
		a.ExpectedSHA256 != b.ExpectedSHA256 || a.StagePlanSHA256 != b.StagePlanSHA256 || a.StageResultSHA256 != b.StageResultSHA256 ||
		len(a.Playlists) != len(b.Playlists) {
		return false
	}
	for i := range a.Playlists {
		x, y := a.Playlists[i], b.Playlists[i]
		if x.PersistentID != y.PersistentID || x.CurrentTrackCount != y.CurrentTrackCount || x.ReplacementCount != y.ReplacementCount ||
			!equalIntSlices(x.OriginalPositions, y.OriginalPositions) || !equalIntSlices(x.CurrentOldPositions, y.CurrentOldPositions) ||
			!equalIntSlices(x.CurrentNewPositions, y.CurrentNewPositions) {
			return false
		}
	}
	return true
}

func equalIntSlices(a, b []int) bool {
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

func normalizeClass(value string) string {
	return strings.NewReplacer(" ", "", "_", "", "-", "").Replace(strings.ToLower(value))
}

func printReplacePlan(plan *ReplaceStagedPlan) {
	fmt.Println("=== ステージ済み1曲の置換計画 ===")
	fmt.Printf("削除対象: %s (%s, %s)\n", plan.OldPersistentID, plan.OldClass, plan.OldCloudStatus)
	fmt.Printf("保持対象: %s (%s, %s)\n", plan.NewPersistentID, plan.NewClass, plan.NewCloudStatus)
	fmt.Printf("ローカル音源: %s\n", plan.NewLocation)
	for _, playlist := range plan.Playlists {
		fmt.Printf("プレイリスト: %s 元位置=%v 現在old=%v new=%v\n", playlist.Name, playlist.OriginalPositions, playlist.CurrentOldPositions, playlist.CurrentNewPositions)
	}
}
