package main

import (
	"bufio"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func ReadAndroidPlaylists(root string) ([]AndroidPlaylist, error) {
	var paths []string
	if err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(path), ".m3u") {
			return nil
		}
		paths = append(paths, path)
		return nil
	}); err != nil {
		return nil, err
	}
	sort.Strings(paths)
	playlists := make([]AndroidPlaylist, 0, len(paths))
	for _, path := range paths {
		playlist, err := readAndroidPlaylist(root, path)
		if err != nil {
			return nil, err
		}
		playlists = append(playlists, playlist)
	}
	return playlists, nil
}

func readAndroidPlaylist(root, path string) (AndroidPlaylist, error) {
	playlist := AndroidPlaylist{
		Name: strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)),
		Path: path,
	}
	file, err := os.Open(path)
	if err != nil {
		return playlist, err
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSuffix(scanner.Text(), "\r")
		line = strings.TrimPrefix(line, "\ufeff")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		playlist.Entries = append(playlist.Entries, line)
		candidate := line
		if !filepath.IsAbs(candidate) {
			candidate = filepath.Join(root, filepath.FromSlash(candidate))
		}
		candidate = filepath.Clean(candidate)
		if !samePath(candidate, root) && !pathWithin(candidate, root) {
			playlist.UnsafeEntries = append(playlist.UnsafeEntries, line)
			continue
		}
		info, statErr := os.Stat(candidate)
		if statErr != nil || !info.Mode().IsRegular() {
			playlist.Missing = append(playlist.Missing, line)
		}
	}
	if err := scanner.Err(); err != nil {
		return playlist, fmt.Errorf("%s を読めません: %w", path, err)
	}
	return playlist, nil
}
