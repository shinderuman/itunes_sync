package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"howett.net/plist"
)

type musicLibraryPlist struct {
	ApplicationVersion string                 `plist:"Application Version"`
	Date               time.Time              `plist:"Date"`
	MusicFolder        string                 `plist:"Music Folder"`
	PersistentID       string                 `plist:"Library Persistent ID"`
	Tracks             map[string]*MusicTrack `plist:"Tracks"`
	Playlists          []MusicPlaylist        `plist:"Playlists"`
}

func ReadMusicLibrary(xmlPath, cloudPath string) (*MusicLibrary, error) {
	file, err := os.Open(xmlPath)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	var decoded musicLibraryPlist
	if err := plist.NewDecoder(file).Decode(&decoded); err != nil {
		return nil, fmt.Errorf("Music XMLを解析できません: %w", err)
	}
	library := &MusicLibrary{
		ApplicationVersion: decoded.ApplicationVersion,
		ExportedAt:         decoded.Date,
		MusicFolder:        decoded.MusicFolder,
		PersistentID:       decoded.PersistentID,
		Tracks:             make(map[int]*MusicTrack, len(decoded.Tracks)),
		Playlists:          decoded.Playlists,
	}
	for _, track := range decoded.Tracks {
		if track == nil || track.TrackID == 0 {
			continue
		}
		track.LocationPath = fileURLPath(track.LocationURL)
		if track.LocationPath != "" {
			if info, statErr := os.Stat(track.LocationPath); statErr == nil && info.Mode().IsRegular() {
				track.LocalExists = true
			}
		}
		library.Tracks[track.TrackID] = track
	}

	if cloudPath != "" {
		cloud, err := ReadCloudSnapshot(cloudPath)
		if err != nil {
			return nil, err
		}
		if err := MergeCloudSnapshot(library, cloud); err != nil {
			return nil, err
		}
	}
	sort.Slice(library.Playlists, func(i, j int) bool {
		if library.Playlists[i].ParentPersistentID != library.Playlists[j].ParentPersistentID {
			return library.Playlists[i].ParentPersistentID < library.Playlists[j].ParentPersistentID
		}
		return library.Playlists[i].Name < library.Playlists[j].Name
	})
	return library, nil
}

func ReadCloudSnapshot(path string) (*CloudSnapshot, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var snapshot CloudSnapshot
	if err := json.NewDecoder(file).Decode(&snapshot); err != nil {
		return nil, fmt.Errorf("クラウド状況JSONを解析できません: %w", err)
	}
	n := len(snapshot.PersistentIDs)
	if snapshot.Count != n || len(snapshot.DatabaseIDs) != n || len(snapshot.CloudStatuses) != n || len(snapshot.Kinds) != n {
		return nil, fmt.Errorf("クラウド状況JSONの配列長が一致しません: count=%d ids=%d database=%d status=%d kinds=%d",
			snapshot.Count, n, len(snapshot.DatabaseIDs), len(snapshot.CloudStatuses), len(snapshot.Kinds))
	}
	if len(snapshot.LiveLocations) != 0 && len(snapshot.LiveLocations) != n {
		return nil, fmt.Errorf("クラウド状況JSONのlive_locations配列長が一致しません: ids=%d locations=%d", n, len(snapshot.LiveLocations))
	}
	return &snapshot, nil
}

func MergeCloudSnapshot(library *MusicLibrary, snapshot *CloudSnapshot) error {
	byPersistentID := make(map[string]*MusicTrack, len(library.Tracks))
	for _, track := range library.Tracks {
		if track.PersistentID != "" {
			byPersistentID[track.PersistentID] = track
		}
	}
	matched := 0
	for i, persistentID := range snapshot.PersistentIDs {
		track := byPersistentID[persistentID]
		if track == nil {
			continue
		}
		track.DatabaseID = snapshot.DatabaseIDs[i]
		track.CloudStatus = snapshot.CloudStatuses[i]
		if track.Kind == "" {
			track.Kind = snapshot.Kinds[i]
		}
		if len(snapshot.LiveLocations) == len(snapshot.PersistentIDs) {
			mergeLiveTrackLocation(track, snapshot.LiveLocations[i])
		}
		matched++
	}
	if len(library.Tracks) != 0 && matched == 0 {
		return fmt.Errorf("Music XMLとクラウド状況JSONで一致するPersistent IDがありません")
	}
	return nil
}

func mergeLiveTrackLocation(track *MusicTrack, value string) {
	value = strings.TrimSpace(value)
	if value == "" {
		return
	}
	path := value
	if strings.HasPrefix(strings.ToLower(value), "file:") {
		path = fileURLPath(value)
	} else {
		path = filepath.Clean(value)
	}
	if path == "" {
		return
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	track.LocationPath = path
	track.LocalExists = true
}

func BuildPlaylistMemberships(library *MusicLibrary) map[int][]PlaylistMembership {
	result := make(map[int][]PlaylistMembership)
	for _, playlist := range library.Playlists {
		if !playlist.IsUserPlaylist() || playlist.Folder {
			continue
		}
		for position, item := range playlist.Items {
			result[item.TrackID] = append(result[item.TrackID], PlaylistMembership{
				PlaylistName:         playlist.Name,
				PlaylistPersistentID: playlist.PersistentID,
				Position:             position + 1,
			})
		}
	}
	return result
}
