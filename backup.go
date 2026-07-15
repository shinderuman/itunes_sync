package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"time"
)

const quitMusicScript = `const systemEvents = Application("System Events");
const process = systemEvents.processes.byName("Music");
const wasRunning = process.exists();
if (wasRunning) { Application("Music").quit(); }
JSON.stringify({was_running: wasRunning, running_after: process.exists()});`

type backupManifest struct {
	CreatedAt          time.Time             `json:"created_at"`
	MusicWasQuit       bool                  `json:"music_was_quit"`
	LibraryPackage     string                `json:"library_package"`
	PreviousLibraries  string                `json:"previous_libraries"`
	AuditDirectory     string                `json:"audit_directory,omitempty"`
	PrimaryDestination string                `json:"primary_destination"`
	MirrorDestination  string                `json:"mirror_destination,omitempty"`
	Files              []backupManifestEntry `json:"files"`
}

type backupManifestEntry struct {
	Group        string `json:"group"`
	RelativePath string `json:"relative_path"`
	Size         int64  `json:"size"`
	SHA256       string `json:"sha256"`
}

func RunSafetyBackup(ctx context.Context, cfg SafetyBackupConfig) error {
	library, err := canonicalExistingDir(cfg.LibraryPackage)
	if err != nil {
		return fmt.Errorf("library-package: %w", err)
	}
	previous, err := canonicalExistingDir(cfg.PreviousLibraries)
	if err != nil {
		return fmt.Errorf("previous-libraries: %w", err)
	}
	output, err := canonicalFuturePath(cfg.OutputDir)
	if err != nil {
		return err
	}
	if _, statErr := os.Stat(output); statErr == nil {
		return fmt.Errorf("バックアップ先が既に存在します。上書きしません: %s", output)
	} else if !os.IsNotExist(statErr) {
		return statErr
	}
	if pathWithin(output, library) || pathWithin(output, previous) || samePath(output, library) || samePath(output, previous) {
		return fmt.Errorf("バックアップ先がMusicライブラリ配下です: %s", output)
	}

	mirror := ""
	if cfg.MirrorDir != "" {
		mirror, err = canonicalFuturePath(cfg.MirrorDir)
		if err != nil {
			return err
		}
		if samePath(mirror, output) {
			return fmt.Errorf("mirror と output が同じです")
		}
		if _, statErr := os.Stat(mirror); statErr == nil {
			return fmt.Errorf("二重バックアップ先が既に存在します。上書きしません: %s", mirror)
		} else if !os.IsNotExist(statErr) {
			return statErr
		}
	}

	auditDir := ""
	if cfg.AuditDir != "" {
		auditDir, err = canonicalExistingDir(cfg.AuditDir)
		if err != nil {
			return fmt.Errorf("audit-dir: %w", err)
		}
	}

	fmt.Println("=== Musicライブラリ安全バックアップ ===")
	fmt.Printf("現在のライブラリ: %s\n", library)
	fmt.Printf("以前のライブラリ: %s\n", previous)
	fmt.Printf("Mac内バックアップ: %s\n", output)
	if mirror != "" {
		fmt.Printf("別ドライブバックアップ: %s\n", mirror)
	}

	musicWasQuit := false
	if !cfg.SkipQuitMusic {
		fmt.Println("整合した状態でコピーするためMusicを終了しています...")
		wasQuit, quitErr := quitMusic(ctx)
		if quitErr != nil {
			return quitErr
		}
		musicWasQuit = wasQuit
		fmt.Println("Music終了後のライブラリ書き込み完了を待っています...")
		if err := waitForDirectoryQuiescence(ctx, library, 3*time.Second, 30*time.Second); err != nil {
			return fmt.Errorf("Musicライブラリが安定しません: %w", err)
		}
	}

	fmt.Println("元データのSHA-256台帳を作成しています...")
	libraryEntries, err := hashDirectory(library, "current-library")
	if err != nil {
		return err
	}
	previousEntries, err := hashDirectory(previous, "previous-libraries")
	if err != nil {
		return err
	}
	entries := append(libraryEntries, previousEntries...)

	destinations := []string{output}
	if mirror != "" {
		destinations = append(destinations, mirror)
	}
	for _, destination := range destinations {
		fmt.Printf("コピー中: %s\n", destination)
		if err := os.MkdirAll(destination, 0o755); err != nil {
			return err
		}
		currentDestination := filepath.Join(destination, "current", filepath.Base(library))
		previousDestination := filepath.Join(destination, "previous", filepath.Base(previous))
		if err := copyDirectoryWithMetadata(ctx, library, currentDestination); err != nil {
			return err
		}
		if err := copyDirectoryWithMetadata(ctx, previous, previousDestination); err != nil {
			return err
		}
		if auditDir != "" {
			if err := copyAuditEvidence(auditDir, filepath.Join(destination, "audit-evidence")); err != nil {
				return err
			}
		}
		fmt.Printf("コピー検証中: %s\n", destination)
		if err := verifyBackupEntries(currentDestination, "current-library", entries); err != nil {
			return err
		}
		if err := verifyBackupEntries(previousDestination, "previous-libraries", entries); err != nil {
			return err
		}
	}

	// A late Music shutdown write must never leave both copies internally
	// consistent but different from the now-current source library.
	finalLibraryEntries, err := hashDirectory(library, "current-library")
	if err != nil {
		return err
	}
	if !sameBackupEntries(libraryEntries, finalLibraryEntries) {
		return fmt.Errorf("バックアップ中に元のMusicライブラリが変化しました。コピーを有効扱いしません")
	}

	manifest := backupManifest{
		CreatedAt:          time.Now(),
		MusicWasQuit:       musicWasQuit,
		LibraryPackage:     library,
		PreviousLibraries:  previous,
		AuditDirectory:     auditDir,
		PrimaryDestination: output,
		MirrorDestination:  mirror,
		Files:              entries,
	}
	for _, destination := range destinations {
		if err := writeJSONAtomic(filepath.Join(destination, "backup-manifest.json"), manifest); err != nil {
			return err
		}
	}
	fmt.Println("安全バックアップとSHA-256検証が完了しました。Musicは終了したままです。")
	return nil
}

type directoryStateEntry struct {
	Size      int64
	Mode      fs.FileMode
	ModTimeNS int64
}

func waitForDirectoryQuiescence(ctx context.Context, root string, stableFor, timeout time.Duration) error {
	if stableFor <= 0 || timeout < stableFor {
		return fmt.Errorf("不正な安定待機時間です: stable=%s timeout=%s", stableFor, timeout)
	}
	deadline := time.Now().Add(timeout)
	previous, err := snapshotDirectoryState(root)
	if err != nil {
		return err
	}
	stableSince := time.Now()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case now := <-ticker.C:
			current, err := snapshotDirectoryState(root)
			if err != nil {
				return err
			}
			if !sameDirectoryState(previous, current) {
				previous = current
				stableSince = now
			}
			if now.Sub(stableSince) >= stableFor {
				return nil
			}
			if now.After(deadline) {
				return fmt.Errorf("%s以内に%s間の静止を確認できませんでした", timeout, stableFor)
			}
		}
	}
}

func snapshotDirectoryState(root string) (map[string]directoryStateEntry, error) {
	state := make(map[string]directoryStateEntry)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		state[relative] = directoryStateEntry{Size: info.Size(), Mode: info.Mode(), ModTimeNS: info.ModTime().UnixNano()}
		return nil
	})
	return state, err
}

func sameDirectoryState(a, b map[string]directoryStateEntry) bool {
	if len(a) != len(b) {
		return false
	}
	for path, value := range a {
		if other, ok := b[path]; !ok || other != value {
			return false
		}
	}
	return true
}

func sameBackupEntries(a, b []backupManifestEntry) bool {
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

func quitMusic(ctx context.Context) (bool, error) {
	cmd := exec.CommandContext(ctx, "osascript", "-l", "JavaScript", "-e", quitMusicScript)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil {
		return false, fmt.Errorf("Musicを終了できません: %w: %s", err, stderr.String())
	}
	var result struct {
		WasRunning   bool `json:"was_running"`
		RunningAfter bool `json:"running_after"`
	}
	if err := json.Unmarshal(output, &result); err != nil {
		return false, fmt.Errorf("Music終了結果を解析できません: %w", err)
	}
	if result.RunningAfter {
		return false, errors.New("Musicが終了していません。アップロード中の終了確認ダイアログがあれば、安全に終了を選んでから再実行してください")
	}
	return result.WasRunning, nil
}

func copyDirectoryWithMetadata(ctx context.Context, source, destination string) error {
	if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "ditto", "--rsrc", "--extattr", "--acl", source, destination)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s のコピーに失敗しました: %w: %s", source, err, stderr.String())
	}
	return nil
}

func hashDirectory(root, group string) ([]backupManifestEntry, error) {
	var entries []backupManifestEntry
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		hash, err := sha256File(path)
		if err != nil {
			return err
		}
		entries = append(entries, backupManifestEntry{Group: group, RelativePath: relative, Size: info.Size(), SHA256: hash})
		return nil
	})
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Group != entries[j].Group {
			return entries[i].Group < entries[j].Group
		}
		return entries[i].RelativePath < entries[j].RelativePath
	})
	return entries, err
}

func verifyBackupEntries(root, group string, entries []backupManifestEntry) error {
	for _, entry := range entries {
		if entry.Group != group {
			continue
		}
		path := filepath.Join(root, entry.RelativePath)
		info, err := os.Stat(path)
		if err != nil {
			return fmt.Errorf("コピー検証: %s: %w", path, err)
		}
		if info.Size() != entry.Size {
			return fmt.Errorf("コピー検証: サイズ不一致: %s", path)
		}
		hash, err := sha256File(path)
		if err != nil {
			return err
		}
		if hash != entry.SHA256 {
			return fmt.Errorf("コピー検証: SHA-256不一致: %s", path)
		}
	}
	return nil
}

func copyAuditEvidence(source, destination string) error {
	files := []string{"music-library.xml", "cloud-tracks.json", "summary.json", "issues.csv", "playlist-impact.csv", "report.html"}
	if err := os.MkdirAll(destination, 0o755); err != nil {
		return err
	}
	for _, name := range files {
		sourcePath := filepath.Join(source, name)
		if _, err := os.Stat(sourcePath); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return err
		}
		if err := copyFileAtomic(sourcePath, filepath.Join(destination, name)); err != nil {
			return err
		}
	}
	return nil
}
