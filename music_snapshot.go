package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
)

const exportMusicXMLScript = `on run argv
	set outputPath to item 1 of argv
	tell application "Music"
		export source 1 as XML to POSIX file outputPath
	end tell
end run`

const exportCloudSnapshotScript = `function run(argv) {
  const music = Application("Music");
  const library = music.libraryPlaylists[0];
  const tracks = library.tracks;
  const ids = tracks.persistentID();
  const databaseIDs = tracks.databaseID();
  const statuses = tracks.cloudStatus().map(function (value) { return String(value); });
  const kinds = tracks.kind().map(function (value) { return String(value); });
	const classes = tracks.class().map(function (value) { return String(value); });
	const liveLocations = new Array(ids.length).fill("");
  if (ids.length !== databaseIDs.length || ids.length !== statuses.length || ids.length !== kinds.length || ids.length !== classes.length) {
    throw new Error("Music changed while reading cloud status; retry the audit");
  }
	// Music XML may lag immediately after a download or metadata-driven file move.
	// Query every file track individually; shared tracks have no location and make
	// a vectorized all-track location request fail.
	for (let i = 0; i < ids.length; i++) {
		if (String(classes[i]).toLowerCase() !== "filetrack") continue;
		try {
			const location = tracks[i].location();
			liveLocations[i] = location ? String(location) : "";
		} catch (_) {}
	}
  return JSON.stringify({
    captured_at: new Date().toISOString(),
    library_name: library.name(),
    count: ids.length,
    persistent_ids: ids,
    database_ids: databaseIDs,
    cloud_statuses: statuses,
    kinds: kinds,
		live_locations: liveLocations
  });
}`

func PrepareMusicSnapshots(ctx context.Context, cfg AuditConfig) (string, string, error) {
	if cfg.SkipMusic {
		return "", "", nil
	}

	xmlPath := cfg.MusicXML
	if xmlPath == "" {
		xmlPath = filepath.Join(cfg.OutputDir, "music-library.xml")
		fmt.Println("MusicライブラリをXMLへ書き出しています（読み取り専用）...")
		if err := exportMusicXML(ctx, xmlPath); err != nil {
			return "", "", err
		}
	} else {
		var err error
		xmlPath, err = canonicalExistingFile(xmlPath)
		if err != nil {
			return "", "", fmt.Errorf("music-xml: %w", err)
		}
		if cfg.KeepSnapshots {
			destination := filepath.Join(cfg.OutputDir, "music-library.xml")
			if !samePath(xmlPath, destination) {
				if err := copyFileAtomic(xmlPath, destination); err != nil {
					return "", "", err
				}
				xmlPath = destination
			}
		}
	}

	cloudPath := cfg.CloudJSON
	if cloudPath == "" {
		cloudPath = filepath.Join(cfg.OutputDir, "cloud-tracks.json")
		fmt.Println("Musicからクラウド状況を読み取っています（読み取り専用）...")
		if err := exportCloudSnapshot(ctx, cloudPath); err != nil {
			return "", "", err
		}
	} else {
		var err error
		cloudPath, err = canonicalExistingFile(cloudPath)
		if err != nil {
			return "", "", fmt.Errorf("cloud-json: %w", err)
		}
		if cfg.KeepSnapshots {
			destination := filepath.Join(cfg.OutputDir, "cloud-tracks.json")
			if !samePath(cloudPath, destination) {
				if err := copyFileAtomic(cloudPath, destination); err != nil {
					return "", "", err
				}
				cloudPath = destination
			}
		}
	}
	return xmlPath, cloudPath, nil
}

func exportMusicXML(ctx context.Context, destination string) error {
	if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
		return err
	}
	temporary := destination + ".tmp"
	_ = os.Remove(temporary)
	cmd := exec.CommandContext(ctx, "osascript", "-e", exportMusicXMLScript, temporary)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		_ = os.Remove(temporary)
		return fmt.Errorf("Music XMLの書き出しに失敗しました: %w: %s", err, stderr.String())
	}
	if err := os.Rename(temporary, destination); err != nil {
		_ = os.Remove(temporary)
		return err
	}
	return nil
}

func exportCloudSnapshot(ctx context.Context, destination string) error {
	if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
		return err
	}
	temporary := destination + ".tmp"
	file, err := os.Create(temporary)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "osascript", "-l", "JavaScript", "-e", exportCloudSnapshotScript)
	var stderr bytes.Buffer
	cmd.Stdout = file
	cmd.Stderr = &stderr
	runErr := cmd.Run()
	closeErr := file.Close()
	if runErr != nil {
		_ = os.Remove(temporary)
		return fmt.Errorf("クラウド状況の読み取りに失敗しました: %w: %s", runErr, stderr.String())
	}
	if closeErr != nil {
		_ = os.Remove(temporary)
		return closeErr
	}
	if err := os.Rename(temporary, destination); err != nil {
		_ = os.Remove(temporary)
		return err
	}
	return nil
}

func canonicalExistingFile(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("通常ファイルではありません: %s", resolved)
	}
	return filepath.Clean(resolved), nil
}

func copyFileAtomic(source, destination string) error {
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()
	if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
		return err
	}
	temporary := destination + ".tmp"
	output, err := os.Create(temporary)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(output, input)
	closeErr := output.Close()
	if copyErr != nil {
		_ = os.Remove(temporary)
		return copyErr
	}
	if closeErr != nil {
		_ = os.Remove(temporary)
		return closeErr
	}
	if err := os.Rename(temporary, destination); err != nil {
		_ = os.Remove(temporary)
		return err
	}
	return nil
}
