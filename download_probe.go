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
	"sort"
	"strconv"
	"strings"
	"time"
)

const probeOneDownloadScript = `on run argv
	set targetPID to item 1 of argv
	set timeoutSeconds to (item 2 of argv) as integer
	tell application "Music"
		set targetMatches to every track of library playlist 1 whose persistent ID is targetPID
		if (count of targetMatches) is not 1 then error "対象曲を一意に取得できません"
		set targetTrack to item 1 of targetMatches
		set statusBefore to ""
		try
			set statusBefore to (cloud status of targetTrack) as text
		end try
		set locationBefore to ""
		try
			set locationBefore to POSIX path of (get location of targetTrack)
		end try
		if locationBefore is not "" then
			return targetPID & tab & "already_local" & tab & statusBefore & tab & ((class of targetTrack) as text) & tab & locationBefore
		end if
		download targetTrack
	end tell
	set deadline to (current date) + timeoutSeconds
	repeat while (current date) < deadline
		delay 0.25
		tell application "System Events"
			tell process "Music"
				repeat with candidateWindow in every window
					set messageText to ""
					try
						set messageText to (value of every static text of candidateWindow) as text
					end try
					if messageText contains "ダウンロード中に問題が起きました" and messageText contains "ファイルが壊れているようです" then
						if exists button "OK" of candidateWindow then click button "OK" of candidateWindow
						return targetPID & tab & "server_file_corrupt" & tab & statusBefore & tab & "" & tab & ""
					end if
				end repeat
			end tell
		end tell
		tell application "Music"
			set currentMatches to every track of library playlist 1 whose persistent ID is targetPID
			if (count of currentMatches) is not 1 then return targetPID & tab & "track_disappeared" & tab & statusBefore & tab & "" & tab & ""
			set currentTrack to item 1 of currentMatches
			set currentLocation to ""
			try
				set currentLocation to POSIX path of (get location of currentTrack)
			end try
			if currentLocation is not "" then
				set currentStatus to ""
				try
					set currentStatus to (cloud status of currentTrack) as text
				end try
				return targetPID & tab & "downloaded" & tab & currentStatus & tab & ((class of currentTrack) as text) & tab & currentLocation
			end if
		end tell
	end repeat
	return targetPID & tab & "timeout" & tab & statusBefore & tab & "" & tab & ""
end run`

type DownloadProbePlan struct {
	SchemaVersion    int                 `json:"schema_version"`
	CreatedAt        time.Time           `json:"created_at"`
	ExecuteRequested bool                `json:"execute_requested"`
	RecoveryPlanJSON string              `json:"recovery_plan_json"`
	RecoveryPlanHash string              `json:"recovery_plan_sha256"`
	Actions          []string            `json:"actions"`
	TimeoutSeconds   int                 `json:"timeout_seconds"`
	Tracks           []RecoveryPlanTrack `json:"tracks"`
}

type DownloadProbeResult struct {
	SchemaVersion int                 `json:"schema_version"`
	StartedAt     time.Time           `json:"started_at"`
	FinishedAt    time.Time           `json:"finished_at,omitempty"`
	Phase         string              `json:"phase"`
	Error         string              `json:"error,omitempty"`
	Counts        map[string]int      `json:"counts"`
	Items         []DownloadProbeItem `json:"items"`
}

type DownloadProbeItem struct {
	PersistentID   string    `json:"persistent_id"`
	Name           string    `json:"name"`
	Action         string    `json:"action"`
	Result         string    `json:"result"`
	CloudStatus    string    `json:"cloud_status,omitempty"`
	ClassName      string    `json:"class_name,omitempty"`
	Location       string    `json:"location,omitempty"`
	LocationSHA256 string    `json:"location_sha256,omitempty"`
	DecodeChecked  bool      `json:"decode_checked"`
	CheckedAt      time.Time `json:"checked_at"`
}

func RunDownloadProbes(ctx context.Context, cfg DownloadProbeConfig) (returnErr error) {
	planPath, err := canonicalExistingFile(cfg.RecoveryPlanJSON)
	if err != nil {
		return fmt.Errorf("plan: %w", err)
	}
	var recovery RecoveryPlan
	if err := readJSONFile(planPath, &recovery); err != nil {
		return err
	}
	if recovery.SchemaVersion != 1 || !recovery.ReadOnly {
		return errors.New("未対応または読み取り専用でないrecovery-plan.jsonです")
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
	selectedActions := parseActionFilter(cfg.Actions)
	var tracks []RecoveryPlanTrack
	for _, track := range recovery.Tracks {
		if !strings.HasPrefix(track.Action, "download_probe_") {
			continue
		}
		if len(selectedActions) > 0 {
			if _, ok := selectedActions[track.Action]; !ok {
				continue
			}
		}
		tracks = append(tracks, track)
	}
	sort.Slice(tracks, func(i, j int) bool {
		if tracks[i].Action != tracks[j].Action {
			return tracks[i].Action < tracks[j].Action
		}
		return tracks[i].PersistentID < tracks[j].PersistentID
	})
	if cfg.Skip > 0 {
		if cfg.Skip >= len(tracks) {
			tracks = nil
		} else {
			tracks = tracks[cfg.Skip:]
		}
	}
	if cfg.Limit > 0 && len(tracks) > cfg.Limit {
		tracks = tracks[:cfg.Limit]
	}
	if len(tracks) == 0 {
		return errors.New("条件に一致するダウンロード試験対象がありません")
	}
	hash, err := sha256File(planPath)
	if err != nil {
		return err
	}
	actions := make([]string, 0, len(selectedActions))
	for action := range selectedActions {
		actions = append(actions, action)
	}
	sort.Strings(actions)
	plan := DownloadProbePlan{
		SchemaVersion: 1, CreatedAt: time.Now(), ExecuteRequested: cfg.Execute,
		RecoveryPlanJSON: planPath, RecoveryPlanHash: hash, Actions: actions,
		TimeoutSeconds: int(cfg.Timeout.Round(time.Second) / time.Second), Tracks: tracks,
	}
	if err := writeJSONAtomic(filepath.Join(output, "download-probe-plan.json"), plan); err != nil {
		return err
	}
	fmt.Printf("ダウンロード試験対象: %d曲\n", len(tracks))
	if !cfg.Execute {
		fmt.Println("ドライラン完了: Musicへのダウンロード命令は0件です。")
		return nil
	}

	resultPath := filepath.Join(output, "download-probe-result.json")
	result := DownloadProbeResult{SchemaVersion: 1, StartedAt: time.Now(), Phase: "running", Counts: make(map[string]int)}
	defer func() {
		result.FinishedAt = time.Now()
		if returnErr != nil {
			result.Phase = "stopped"
			result.Error = returnErr.Error()
		} else {
			result.Phase = "complete"
		}
		if err := writeJSONAtomic(resultPath, result); err != nil && returnErr == nil {
			returnErr = err
		}
	}()
	if err := writeJSONAtomic(resultPath, result); err != nil {
		return err
	}
	for index, track := range tracks {
		fmt.Printf("[%d/%d] %s / %s\n", index+1, len(tracks), track.Name, track.PersistentID)
		item, err := probeOneDownload(ctx, track, plan.TimeoutSeconds)
		if err != nil {
			return err
		}
		result.Items = append(result.Items, item)
		result.Counts[item.Result]++
		if err := writeJSONAtomic(resultPath, result); err != nil {
			return err
		}
		if item.Result == "timeout" || item.Result == "track_disappeared" {
			return fmt.Errorf("想定外の結果%sで安全停止しました: %s", item.Result, item.PersistentID)
		}
	}
	return nil
}

func parseActionFilter(value string) map[string]struct{} {
	result := make(map[string]struct{})
	for _, action := range strings.Split(value, ",") {
		action = strings.TrimSpace(action)
		if action != "" {
			result[action] = struct{}{}
		}
	}
	return result
}

func probeOneDownload(ctx context.Context, track RecoveryPlanTrack, timeoutSeconds int) (DownloadProbeItem, error) {
	cmd := exec.CommandContext(ctx, "osascript", "-e", probeOneDownloadScript, track.PersistentID, strconv.Itoa(timeoutSeconds))
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil {
		return DownloadProbeItem{}, fmt.Errorf("%sのダウンロード試験に失敗しました: %w: %s", track.PersistentID, err, strings.TrimSpace(stderr.String()))
	}
	return parseDownloadProbeOutput(ctx, output, track)
}

func parseDownloadProbeOutput(ctx context.Context, output []byte, track RecoveryPlanTrack) (DownloadProbeItem, error) {
	fields := strings.Split(strings.TrimRight(string(output), "\r\n"), "\t")
	if len(fields) != 5 || fields[0] != track.PersistentID {
		return DownloadProbeItem{}, fmt.Errorf("ダウンロード試験の応答が不正です: %q", string(output))
	}
	item := DownloadProbeItem{
		PersistentID: track.PersistentID, Name: track.Name, Action: track.Action,
		Result: fields[1], CloudStatus: fields[2], ClassName: fields[3], Location: fields[4], CheckedAt: time.Now(),
	}
	if item.Result == "downloaded" || item.Result == "already_local" {
		location, err := canonicalExistingFile(item.Location)
		if err != nil {
			return DownloadProbeItem{}, fmt.Errorf("ダウンロード後の場所: %w", err)
		}
		item.Location = location
		hash, err := sha256File(location)
		if err != nil {
			return DownloadProbeItem{}, err
		}
		if err := verifyAudioDecode(ctx, location); err != nil {
			return DownloadProbeItem{}, fmt.Errorf("ダウンロード後の音源デコード検証: %w", err)
		}
		item.LocationSHA256 = hash
		item.DecodeChecked = true
	}
	return item, nil
}

func readDownloadProbePlan(path string) (*DownloadProbePlan, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var plan DownloadProbePlan
	if err := json.NewDecoder(file).Decode(&plan); err != nil {
		return nil, err
	}
	return &plan, nil
}
