package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const addToStagingPlaylistScript = `on run argv
	set filePath to item 1 of argv
	set playlistName to item 2 of argv
	tell application "Music"
		set matchingPlaylists to every user playlist whose name is my playlistName
		if (count of matchingPlaylists) is 0 then
			set stagingPlaylist to make new user playlist with properties {name:playlistName}
		else if (count of matchingPlaylists) is 1 then
			set stagingPlaylist to item 1 of matchingPlaylists
		else
			error "同名の検証用プレイリストが複数あります"
		end if
		set addedValue to add POSIX file filePath to stagingPlaylist
		if class of addedValue is list then
			if (count of addedValue) is not 1 then error "追加された曲数が1ではありません"
			set addedTrack to item 1 of addedValue
		else
			set addedTrack to addedValue
		end if
		set newPID to persistent ID of addedTrack
		set newDatabaseID to (database ID of addedTrack) as text
		set newClass to (class of addedTrack) as text
		set newCloudStatus to ""
		try
			set newCloudStatus to (cloud status of addedTrack) as text
		end try
		set newLocation to ""
		try
			set locationAlias to get location of addedTrack
			set newLocation to POSIX path of locationAlias
		end try
		set playlistPID to persistent ID of stagingPlaylist
		return newPID & tab & newDatabaseID & tab & newClass & tab & newCloudStatus & tab & newLocation & tab & playlistPID
	end tell
end run`

const verifyStagedTrackScript = `on run argv
	set oldPID to item 1 of argv
	set newPID to item 2 of argv
	set playlistName to item 3 of argv
	tell application "Music"
		set oldCount to count of (every track of library playlist 1 whose persistent ID is my oldPID)
		set newCount to count of (every track of library playlist 1 whose persistent ID is my newPID)
		set matchingPlaylists to every user playlist whose name is my playlistName
		if (count of matchingPlaylists) is not 1 then error "検証用プレイリストを一意に取得できません"
		set stagingPlaylist to item 1 of matchingPlaylists
		set stagedCount to count of (every track of stagingPlaylist whose persistent ID is my newPID)
		return (oldCount as text) & tab & (newCount as text) & tab & (stagedCount as text)
	end tell
end run`

const inspectStagedTrackScript = `on run argv
	set targetPID to item 1 of argv
	set playlistName to item 2 of argv
	tell application "Music"
		set matchingTracks to every track of library playlist 1 whose persistent ID is my targetPID
		if (count of matchingTracks) is not 1 then error "対象曲を一意に取得できません"
		set targetTrack to item 1 of matchingTracks
		set targetDatabaseID to (database ID of targetTrack) as text
		set targetClass to (class of targetTrack) as text
		set targetCloudStatus to ""
		try
			set targetCloudStatus to (cloud status of targetTrack) as text
		end try
		set targetLocation to ""
		try
			set locationAlias to get location of targetTrack
			set targetLocation to POSIX path of locationAlias
		end try
		set matchingPlaylists to every user playlist whose name is my playlistName
		if (count of matchingPlaylists) is not 1 then error "検証用プレイリストを一意に取得できません"
		set stagingPlaylist to item 1 of matchingPlaylists
		return targetPID & tab & targetDatabaseID & tab & targetClass & tab & targetCloudStatus & tab & targetLocation & tab & (persistent ID of stagingPlaylist)
	end tell
end run`

type stagedMusicTrack struct {
	PersistentID string
	DatabaseID   int64
	Class        string
	CloudStatus  string
	Location     string
	PlaylistID   string
}

func RunStageRestore(ctx context.Context, cfg StageRestoreConfig) (returnErr error) {
	plan, err := BuildStageRestorePlan(cfg)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(cfg.OutputDir, 0o755); err != nil {
		return err
	}
	planPath := filepath.Join(cfg.OutputDir, "restore-plan.json")
	resultPath := filepath.Join(cfg.OutputDir, "restore-result.json")

	if err := writeJSONAtomic(planPath, plan); err != nil {
		return err
	}
	fmt.Println("=== 1曲ステージ復元 ===")
	fmt.Printf("元曲: %s / %s\n", plan.OldTrack.Name, plan.OldTrack.Artist)
	if plan.ExpectOldRemoved {
		fmt.Printf("元Persistent ID: %s（Music上で0件であることを必須確認）\n", plan.OldTrack.PersistentID)
	} else {
		fmt.Printf("元Persistent ID: %s（保持し、削除しません）\n", plan.OldTrack.PersistentID)
	}
	fmt.Printf("音源: %s\n", plan.SourcePath)
	fmt.Printf("保存先: %s\n", plan.DestinationPath)
	fmt.Printf("候補確度: %s score=%d\n", plan.SourceConfidence, plan.SourceScore)

	fmt.Println("音源を全編デコード検証しています...")
	if err := verifyAudioDecode(ctx, plan.SourcePath); err != nil {
		return fmt.Errorf("音源の全編デコード検証に失敗しました: %w", err)
	}
	plan.SourceDecodeChecked = true
	if err := writeJSONAtomic(planPath, plan); err != nil {
		return err
	}
	if !cfg.Execute {
		fmt.Println("ドライラン完了: ファイル、Music、プレイリストへの変更は0件です。")
		fmt.Printf("計画: %s\n", planPath)
		return nil
	}

	result := StageRestoreResult{
		SchemaVersion:   1,
		StartedAt:       time.Now(),
		Phase:           "started",
		SourceSHA256:    plan.SourceSHA256,
		OldPersistentID: plan.OldTrack.PersistentID,
		StagingPlaylist: plan.StagingPlaylist,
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

	if plan.CopyRequired {
		fmt.Println("外付けMusic音源へ、上書きなしでコピーしています...")
		if err := copyFileVerifiedNoOverwrite(plan.SourcePath, plan.DestinationPath, plan.SourceSHA256); err != nil {
			return err
		}
		result.Copied = true
	}
	destinationHash, err := sha256File(plan.DestinationPath)
	if err != nil {
		return err
	}
	if destinationHash != plan.SourceSHA256 {
		return fmt.Errorf("コピー後のSHA-256が一致しません: source=%s destination=%s", plan.SourceSHA256, destinationHash)
	}
	result.DestinationSHA256 = destinationHash
	result.Phase = "copied_and_verified"
	if err := writeJSONAtomic(resultPath, result); err != nil {
		return err
	}

	if plan.ExpectOldRemoved {
		fmt.Println("旧IDの削除反映を確認済みとして、検証用プレイリストへローカル音源を追加しています...")
	} else {
		fmt.Println("元曲を残したまま、検証用プレイリストへローカル音源を追加しています...")
	}
	added, err := addTrackToStagingPlaylist(ctx, plan.DestinationPath, plan.StagingPlaylist)
	if err != nil {
		return err
	}
	result.NewPersistentID = added.PersistentID
	result.NewDatabaseID = added.DatabaseID
	result.NewClass = added.Class
	result.NewCloudStatus = added.CloudStatus
	result.NewLocation = added.Location
	result.StagingPlaylistID = added.PlaylistID
	result.Phase = "added_to_music"
	if err := writeJSONAtomic(resultPath, result); err != nil {
		return err
	}

	oldPresent, newPresent, staged, err := verifyStagedTrack(ctx, plan.OldTrack.PersistentID, added.PersistentID, plan.StagingPlaylist)
	if err != nil {
		return err
	}
	result.OldTrackStillPresent = oldPresent
	result.StagingMembershipOK = newPresent && staged
	if plan.ExpectOldRemoved {
		if result.OldTrackStillPresent {
			return errors.New("安全停止: 削除反映済みのはずの旧IDがMusicに再出現しました")
		}
	} else if !result.OldTrackStillPresent {
		return errors.New("安全停止: 元曲がMusicに存在しません")
	}
	if !newPresent {
		return errors.New("追加したローカル曲がMusicに存在しません")
	}

	inspected, err := waitForStagedTrackLocation(ctx, added.PersistentID, plan.StagingPlaylist, 30*time.Second)
	if err != nil {
		return err
	}
	result.NewDatabaseID = inspected.DatabaseID
	result.NewClass = inspected.Class
	result.NewCloudStatus = inspected.CloudStatus
	result.StagingPlaylistID = inspected.PlaylistID
	location := inspected.Location
	location, err = canonicalExistingFile(location)
	if err != nil {
		return fmt.Errorf("追加曲の保存場所: %w", err)
	}
	result.NewLocation = location
	locationHash, err := sha256File(location)
	if err != nil {
		return err
	}
	result.NewLocationSHA256 = locationHash
	if locationHash != plan.SourceSHA256 {
		return fmt.Errorf("Music追加後の音源SHA-256が一致しません: source=%s music=%s", plan.SourceSHA256, locationHash)
	}
	if err := verifyAudioDecode(ctx, location); err != nil {
		return fmt.Errorf("Music追加後の音源デコード検証に失敗しました: %w", err)
	}
	result.NewDecodeChecked = true
	result.Phase = "verified"
	fmt.Printf("ステージ復元成功: 新Persistent ID=%s\n", result.NewPersistentID)
	fmt.Printf("Music上の場所: %s\n", result.NewLocation)
	if plan.ExpectOldRemoved {
		fmt.Println("既存プレイリストは変更していません。旧IDは0件のままです。")
	} else {
		fmt.Println("元曲および既存プレイリストは変更していません。")
	}
	return nil
}

func RunStageVerify(ctx context.Context, cfg StageVerifyConfig) error {
	runDir, err := canonicalExistingDir(cfg.RunDir)
	if err != nil {
		return fmt.Errorf("run: %w", err)
	}
	planPath := filepath.Join(runDir, "restore-plan.json")
	resultPath := filepath.Join(runDir, "restore-result.json")
	var plan StageRestorePlan
	if err := readJSONFile(planPath, &plan); err != nil {
		return err
	}
	var result StageRestoreResult
	if err := readJSONFile(resultPath, &result); err != nil {
		return err
	}
	if plan.SchemaVersion != 1 || result.SchemaVersion != 1 {
		return errors.New("未対応のステージ復元記録バージョンです")
	}
	if plan.OldTrack == nil || plan.OldTrack.PersistentID == "" || result.NewPersistentID == "" {
		return errors.New("ステージ復元記録に曲IDがありません")
	}
	if result.OldPersistentID != plan.OldTrack.PersistentID || result.SourceSHA256 != plan.SourceSHA256 {
		return errors.New("restore-plan.json と restore-result.json が一致しません")
	}

	oldPresent, newPresent, staged, err := verifyStagedTrack(ctx, plan.OldTrack.PersistentID, result.NewPersistentID, plan.StagingPlaylist)
	if err != nil {
		return err
	}
	result.OldTrackStillPresent = oldPresent
	result.StagingMembershipOK = newPresent && staged
	if plan.ExpectOldRemoved {
		if result.OldTrackStillPresent {
			return errors.New("安全停止: 削除反映済みのはずの旧IDがMusicに再出現しました")
		}
	} else if !result.OldTrackStillPresent {
		return errors.New("安全停止: 元曲がMusicに存在しません")
	}
	if !newPresent {
		return errors.New("追加したローカル曲がMusicに存在しません")
	}

	inspected, err := waitForStagedTrackLocation(ctx, result.NewPersistentID, plan.StagingPlaylist, 30*time.Second)
	if err != nil {
		return err
	}
	location, err := canonicalExistingFile(inspected.Location)
	if err != nil {
		return fmt.Errorf("追加曲の保存場所: %w", err)
	}
	hash, err := sha256File(location)
	if err != nil {
		return err
	}
	if hash != plan.SourceSHA256 {
		return fmt.Errorf("Music追加後の音源SHA-256が一致しません: source=%s music=%s", plan.SourceSHA256, hash)
	}
	if err := verifyAudioDecode(ctx, location); err != nil {
		return fmt.Errorf("Music追加後の音源デコード検証に失敗しました: %w", err)
	}
	result.NewDatabaseID = inspected.DatabaseID
	result.NewClass = inspected.Class
	result.NewCloudStatus = inspected.CloudStatus
	result.NewLocation = location
	result.NewLocationSHA256 = hash
	result.NewDecodeChecked = true
	result.StagingPlaylistID = inspected.PlaylistID
	result.Phase = "verified"
	result.Error = ""
	result.FinishedAt = time.Now()
	if err := writeJSONAtomic(resultPath, result); err != nil {
		return err
	}
	fmt.Printf("ステージ復元を検証しました: %s\n", result.NewPersistentID)
	fmt.Printf("Music上の場所: %s\n", result.NewLocation)
	if !result.StagingMembershipOK {
		fmt.Println("注意: クラウド同期により検証用プレイリストは元のクラウド曲IDへ付け替えられました。")
	}
	if plan.ExpectOldRemoved {
		fmt.Println("削除済み旧IDは0件のまま、ローカル追加曲はMusicに存在します。")
	} else {
		fmt.Println("元曲とローカル追加曲の両方がMusicに存在します。")
	}
	return nil
}

func BuildStageRestorePlan(cfg StageRestoreConfig) (*StageRestorePlan, error) {
	auditPath, err := canonicalExistingFile(cfg.AuditJSON)
	if err != nil {
		return nil, fmt.Errorf("audit: %w", err)
	}
	file, err := os.Open(auditPath)
	if err != nil {
		return nil, err
	}
	var audit AuditResult
	decodeErr := json.NewDecoder(file).Decode(&audit)
	closeErr := file.Close()
	if decodeErr != nil {
		return nil, fmt.Errorf("audit.jsonを解析できません: %w", decodeErr)
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if !audit.Summary.ReadOnly {
		return nil, errors.New("読み取り専用監査のaudit.jsonではありません")
	}

	pid := strings.ToUpper(strings.TrimSpace(cfg.PersistentID))
	var selected *TrackAudit
	for i := range audit.Tracks {
		if strings.ToUpper(audit.Tracks[i].Track.PersistentID) == pid {
			if selected != nil {
				return nil, fmt.Errorf("Persistent IDが監査内で重複しています: %s", pid)
			}
			selected = &audit.Tracks[i]
		}
	}
	if selected == nil {
		return nil, fmt.Errorf("Persistent IDが監査にありません: %s", pid)
	}
	if selected.Track == nil {
		return nil, errors.New("監査の曲情報が空です")
	}
	if selected.State == "healthy_local" {
		return nil, errors.New("既に正常なローカル音源があるためステージ復元しません")
	}

	mediaRootValue := cfg.MediaRoot
	if strings.TrimSpace(mediaRootValue) == "" {
		mediaRootValue = audit.Config.MediaRoot
	}
	mediaRoot, err := canonicalExistingDir(mediaRootValue)
	if err != nil {
		return nil, fmt.Errorf("media-root: %w", err)
	}
	backupRoot, err := canonicalExistingDir(audit.Config.BackupRoot)
	if err != nil {
		return nil, fmt.Errorf("監査のbackup-root: %w", err)
	}

	sourceKind, match, err := selectCertainRestoreSource(*selected)
	if err != nil {
		return nil, err
	}
	sourcePath, err := canonicalExistingFile(match.Best.Path)
	if err != nil {
		return nil, fmt.Errorf("復元元: %w", err)
	}
	allowedRoot := backupRoot
	if sourceKind == "media" {
		allowedRoot = mediaRoot
	}
	if !samePath(sourcePath, allowedRoot) && !pathWithin(sourcePath, allowedRoot) {
		return nil, fmt.Errorf("復元元が監査対象%sルート外です: %s", sourceKind, sourcePath)
	}

	destination := sourcePath
	copyRequired := sourceKind == "backup"
	if copyRequired {
		relative := filepath.Clean(match.Best.RelativePath)
		if relative == "." || filepath.IsAbs(relative) || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			return nil, fmt.Errorf("安全でない復元先相対パスです: %s", match.Best.RelativePath)
		}
		destination, err = canonicalFuturePath(filepath.Join(mediaRoot, relative))
		if err != nil {
			return nil, err
		}
		if !pathWithin(destination, mediaRoot) {
			return nil, fmt.Errorf("復元先がmedia-root外です: %s", destination)
		}
		if _, statErr := os.Lstat(destination); statErr == nil {
			return nil, fmt.Errorf("復元先が既に存在します。上書きしません: %s", destination)
		} else if !os.IsNotExist(statErr) {
			return nil, statErr
		}
	}

	output, err := canonicalFuturePath(cfg.OutputDir)
	if err != nil {
		return nil, fmt.Errorf("output: %w", err)
	}
	if pathWithin(output, mediaRoot) || pathWithin(output, backupRoot) || samePath(output, mediaRoot) || samePath(output, backupRoot) {
		return nil, errors.New("実行記録の出力先を音源ルート配下にはできません")
	}
	cfg.OutputDir = output
	if strings.TrimSpace(cfg.StagingPlaylist) == "" {
		return nil, errors.New("検証用プレイリスト名が空です")
	}

	auditHash, err := sha256File(auditPath)
	if err != nil {
		return nil, err
	}
	sourceHash, err := sha256File(sourcePath)
	if err != nil {
		return nil, err
	}
	plan := &StageRestorePlan{
		SchemaVersion:      1,
		CreatedAt:          time.Now(),
		ExecuteRequested:   cfg.Execute,
		AuditJSON:          auditPath,
		AuditSHA256:        auditHash,
		OldTrack:           selected.Track,
		OldState:           selected.State,
		OldRecommendation:  selected.Recommendation,
		OldMemberships:     append([]PlaylistMembership(nil), selected.PlaylistMembership...),
		ExpectOldRemoved:   cfg.ExpectOldRemoved,
		SourceKind:         sourceKind,
		SourcePath:         sourcePath,
		SourceRelativePath: match.Best.RelativePath,
		SourceConfidence:   match.Confidence,
		SourceScore:        match.Best.Score,
		SourceReasons:      match.Best.Reasons,
		SourceSHA256:       sourceHash,
		MediaRoot:          mediaRoot,
		DestinationPath:    destination,
		CopyRequired:       copyRequired,
		StagingPlaylist:    cfg.StagingPlaylist,
		SafetyNotes: []string{
			"既存プレイリストは変更しない",
			"既存ファイルは上書きしない",
			"追加前後にSHA-256と全編デコードを検証する",
		},
	}
	if cfg.ExpectOldRemoved {
		plan.SafetyNotes = append([]string{"追加後も旧Persistent IDが0件であることを確認する"}, plan.SafetyNotes...)
	} else {
		plan.SafetyNotes = append([]string{"元のMusic曲は削除しない"}, plan.SafetyNotes...)
	}
	return plan, nil
}

func selectCertainRestoreSource(audit TrackAudit) (string, MatchResult, error) {
	type sourceCandidate struct {
		kind  string
		match MatchResult
	}
	var candidates []sourceCandidate
	if safeAutomaticRestoreMatch(audit.MediaMatch) {
		candidates = append(candidates, sourceCandidate{kind: "media", match: audit.MediaMatch})
	}
	if safeAutomaticRestoreMatch(audit.BackupMatch) {
		candidates = append(candidates, sourceCandidate{kind: "backup", match: audit.BackupMatch})
	}
	if len(candidates) == 0 {
		return "", MatchResult{}, errors.New("一意で確度の高いローカル音源候補がないため自動処理しません")
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		a := candidates[i]
		b := candidates[j]
		if a.match.Best.Score != b.match.Best.Score {
			return a.match.Best.Score > b.match.Best.Score
		}
		if a.match.Confidence != b.match.Confidence {
			return a.match.Confidence == "exact_path"
		}
		// With equivalent evidence, prefer the already-present media file so
		// no copy is needed. Never prefer media merely because it was scanned
		// first when the backup match is stronger.
		return a.kind == "media"
	})
	return candidates[0].kind, candidates[0].match, nil
}

func safeAutomaticRestoreMatch(result MatchResult) bool {
	if !certainMatch(result) || result.Best == nil {
		return false
	}
	reasons := result.Best.Reasons
	if strings.Contains(reasons, "相対パス一致") {
		return true
	}
	return strings.Contains(reasons, "曲名一致") &&
		strings.Contains(reasons, "アルバム一致") &&
		strings.Contains(reasons, "再生時間±")
}

func verifyAudioDecode(ctx context.Context, path string) error {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		return errors.New("ffmpegが見つかりません")
	}
	cmd := exec.CommandContext(ctx, ffmpeg, "-nostdin", "-v", "error", "-xerror", "-i", path, "-map", "0:a:0", "-f", "null", "-")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func copyFileVerifiedNoOverwrite(source, destination, expectedHash string) error {
	if _, err := os.Lstat(destination); err == nil {
		return fmt.Errorf("復元先が既に存在します。上書きしません: %s", destination)
	} else if !os.IsNotExist(err) {
		return err
	}
	info, err := os.Stat(source)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(destination), ".itunes-sync-part-*")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	input, err := os.Open(source)
	if err != nil {
		temporary.Close()
		return err
	}
	_, copyErr := io.Copy(temporary, input)
	inputCloseErr := input.Close()
	syncErr := temporary.Sync()
	closeErr := temporary.Close()
	if copyErr != nil {
		return copyErr
	}
	if inputCloseErr != nil {
		return inputCloseErr
	}
	if syncErr != nil {
		return syncErr
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Chmod(temporaryPath, info.Mode().Perm()); err != nil {
		return err
	}
	if err := os.Chtimes(temporaryPath, info.ModTime(), info.ModTime()); err != nil {
		return err
	}
	temporaryHash, err := sha256File(temporaryPath)
	if err != nil {
		return err
	}
	if temporaryHash != expectedHash {
		return fmt.Errorf("一時コピーのSHA-256が一致しません: source=%s temporary=%s", expectedHash, temporaryHash)
	}
	if _, err := os.Lstat(destination); err == nil {
		return fmt.Errorf("コピー中に復元先が作成されました。上書きしません: %s", destination)
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.Rename(temporaryPath, destination); err != nil {
		return err
	}
	return nil
}

func addTrackToStagingPlaylist(ctx context.Context, path, playlistName string) (stagedMusicTrack, error) {
	cmd := exec.CommandContext(ctx, "osascript", "-e", addToStagingPlaylistScript, path, playlistName)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return stagedMusicTrack{}, fmt.Errorf("Musicへのステージ追加に失敗しました: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return parseStagedMusicTrack(stdout.String())
}

func inspectStagedMusicTrack(ctx context.Context, persistentID, playlistName string) (stagedMusicTrack, error) {
	cmd := exec.CommandContext(ctx, "osascript", "-e", inspectStagedTrackScript, persistentID, playlistName)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return stagedMusicTrack{}, fmt.Errorf("Music追加曲の読み取りに失敗しました: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return parseStagedMusicTrack(stdout.String())
}

func waitForStagedTrackLocation(ctx context.Context, persistentID, playlistName string, timeout time.Duration) (stagedMusicTrack, error) {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	var last stagedMusicTrack
	var lastErr error
	for {
		last, lastErr = inspectStagedMusicTrack(ctx, persistentID, playlistName)
		if lastErr == nil && last.Location != "" {
			return last, nil
		}
		select {
		case <-ctx.Done():
			return stagedMusicTrack{}, ctx.Err()
		case <-deadline.C:
			if lastErr != nil {
				return stagedMusicTrack{}, lastErr
			}
			return stagedMusicTrack{}, errors.New("追加曲のローカル保存場所を30秒以内に確認できません。stage-verifyで再確認できます")
		case <-ticker.C:
		}
	}
}

func parseStagedMusicTrack(output string) (stagedMusicTrack, error) {
	fields := strings.Split(strings.TrimSpace(output), "\t")
	if len(fields) != 6 {
		return stagedMusicTrack{}, fmt.Errorf("Musicの曲情報を解析できません: %q", output)
	}
	databaseID, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil {
		return stagedMusicTrack{}, fmt.Errorf("Music database IDを解析できません: %w", err)
	}
	if fields[0] == "" {
		return stagedMusicTrack{}, errors.New("Musicが新しいPersistent IDを返しませんでした")
	}
	return stagedMusicTrack{
		PersistentID: fields[0],
		DatabaseID:   databaseID,
		Class:        fields[2],
		CloudStatus:  fields[3],
		Location:     fields[4],
		PlaylistID:   fields[5],
	}, nil
}

func readJSONFile(path string, value any) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	if err := json.NewDecoder(file).Decode(value); err != nil {
		return fmt.Errorf("%sを解析できません: %w", path, err)
	}
	return nil
}

func verifyStagedTrack(ctx context.Context, oldPID, newPID, playlistName string) (bool, bool, bool, error) {
	cmd := exec.CommandContext(ctx, "osascript", "-e", verifyStagedTrackScript, oldPID, newPID, playlistName)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return false, false, false, fmt.Errorf("Music追加後の確認に失敗しました: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	fields := strings.Split(strings.TrimSpace(stdout.String()), "\t")
	if len(fields) != 3 {
		return false, false, false, fmt.Errorf("Music追加後の確認結果を解析できません: %q", stdout.String())
	}
	return fields[0] == "1", fields[1] == "1", fields[2] == "1", nil
}
