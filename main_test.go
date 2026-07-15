package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDestructiveCommandsAreUnavailable(t *testing.T) {
	for _, command := range []string{"apply", "restore", "delete"} {
		if err := run(context.Background(), []string{command}); err == nil || !strings.Contains(err.Error(), "読み取り専用") {
			t.Fatalf("%s must be rejected by audit-only build, got %v", command, err)
		}
	}
}

func TestValidateAuditPathsRejectsOutputInsideInputs(t *testing.T) {
	root := t.TempDir()
	media := filepath.Join(root, "media")
	backup := filepath.Join(root, "backup")
	if err := os.MkdirAll(media, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(backup, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := AuditConfig{MediaRoot: media, BackupRoot: backup, OutputDir: filepath.Join(backup, "report")}
	if err := ValidateAuditPaths(&cfg); err == nil {
		t.Fatal("expected output-inside-backup validation error")
	}

	cfg.OutputDir = filepath.Join(root, "safe-output")
	if err := ValidateAuditPaths(&cfg); err != nil {
		t.Fatalf("safe output rejected: %v", err)
	}
}

func TestNormalizeTextHandlesUnicodeAndWhitespace(t *testing.T) {
	if got := normalizeText("  ＡＲＴＩＳＴ　Name  "); got != "artist name" {
		t.Fatalf("normalizeText() = %q", got)
	}
	if normalizeText("ガ") != normalizeText("カ\u3099") {
		t.Fatal("canonically equivalent Japanese text must match")
	}
}

func TestFindBestMatchHighConfidence(t *testing.T) {
	files := []AudioFile{{
		Path: "/backup/Artist/Album/01 Song.m4a", RelativePath: "Artist/Album/01 Song.m4a",
		Title: "Song", Artist: "Artist", AlbumArtist: "Artist", Album: "Album",
		TrackNumber: 1, DiscNumber: 1, DurationMS: 180000,
	}}
	result := findBestMatch(trackDescriptor{
		Title: "Song", Artist: "Artist", AlbumArtist: "Artist", Album: "Album",
		TrackNumber: 1, DiscNumber: 1, DurationMS: 180200,
	}, buildAudioIndex(files))
	if result.Confidence != "high" || result.Best == nil {
		t.Fatalf("expected high match, got %+v", result)
	}
}

func TestFindBestMatchMarksEqualCandidatesAmbiguous(t *testing.T) {
	files := []AudioFile{
		{Path: "/a/one.m4a", RelativePath: "A/one.m4a", Title: "Song", Artist: "Artist", Album: "Album", TrackNumber: 1, DurationMS: 180000},
		{Path: "/b/two.m4a", RelativePath: "B/two.m4a", Title: "Song", Artist: "Artist", Album: "Album", TrackNumber: 1, DurationMS: 180000},
	}
	result := findBestMatch(trackDescriptor{Title: "Song", Artist: "Artist", Album: "Album", TrackNumber: 1, DurationMS: 180000}, buildAudioIndex(files))
	if result.Confidence != "ambiguous" || result.Best == nil || len(result.Alternatives) != 1 {
		t.Fatalf("expected ambiguous match, got %+v", result)
	}
}

func TestReadAndroidPlaylistHandlesBOMAndMissingFiles(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "Artist", "Album"), 0o755); err != nil {
		t.Fatal(err)
	}
	existing := filepath.Join(root, "Artist", "Album", "song.m4a")
	if err := os.WriteFile(existing, []byte("test"), 0o644); err != nil {
		t.Fatal(err)
	}
	playlistPath := filepath.Join(root, "test.m3u")
	content := "\ufeff#EXTM3U\nArtist/Album/song.m4a\nArtist/Album/missing.m4a\n../outside.m4a\n"
	if err := os.WriteFile(playlistPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	playlist, err := readAndroidPlaylist(root, playlistPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(playlist.Entries) != 3 || len(playlist.Missing) != 1 || len(playlist.UnsafeEntries) != 1 {
		t.Fatalf("unexpected playlist result: %+v", playlist)
	}
}

func TestReadMusicLibraryAndMergeCloudSnapshot(t *testing.T) {
	root := t.TempDir()
	localPath := filepath.Join(root, "song.m4a")
	if err := os.WriteFile(localPath, []byte("audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	xmlPath := filepath.Join(root, "library.xml")
	xml := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>Application Version</key><string>1.0</string>
<key>Date</key><date>2026-07-14T00:00:00Z</date>
<key>Music Folder</key><string>file:///tmp/</string>
<key>Library Persistent ID</key><string>LIBRARY</string>
<key>Tracks</key><dict><key>1</key><dict>
<key>Track ID</key><integer>1</integer><key>Name</key><string>Song</string>
<key>Artist</key><string>Artist</string><key>Album</key><string>Album</string>
<key>Total Time</key><integer>180000</integer><key>Persistent ID</key><string>TRACKPID</string>
<key>Track Type</key><string>File</string><key>Location</key><string>` + fileURLForTest(localPath) + `</string>
</dict></dict>
<key>Playlists</key><array><dict><key>Name</key><string>List</string><key>Playlist ID</key><integer>2</integer>
<key>Playlist Persistent ID</key><string>PLAYLISTPID</string><key>Playlist Items</key><array>
<dict><key>Track ID</key><integer>1</integer></dict><dict><key>Track ID</key><integer>1</integer></dict>
</array></dict></array></dict></plist>`
	if err := os.WriteFile(xmlPath, []byte(xml), 0o644); err != nil {
		t.Fatal(err)
	}
	cloudPath := filepath.Join(root, "cloud.json")
	snapshot := CloudSnapshot{
		CapturedAt: "2026-07-14T00:00:00Z", LibraryName: "Library", Count: 1,
		PersistentIDs: []string{"TRACKPID"}, DatabaseIDs: []int64{42},
		CloudStatuses: []string{"matched"}, Kinds: []string{"AAC"},
	}
	data, _ := json.Marshal(snapshot)
	if err := os.WriteFile(cloudPath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	library, err := ReadMusicLibrary(xmlPath, cloudPath)
	if err != nil {
		t.Fatal(err)
	}
	track := library.Tracks[1]
	if track == nil || !track.LocalExists || track.CloudStatus != "matched" || track.DatabaseID != 42 {
		t.Fatalf("unexpected track: %+v", track)
	}
	memberships := BuildPlaylistMemberships(library)
	if len(memberships[1]) != 2 || memberships[1][0].Position != 1 || memberships[1][1].Position != 2 {
		t.Fatalf("playlist order/duplicates lost: %+v", memberships[1])
	}
}

func TestMergeCloudSnapshotUsesExistingExceptionalLiveLocation(t *testing.T) {
	root := t.TempDir()
	localPath := filepath.Join(root, "error-status-song.m4a")
	if err := os.WriteFile(localPath, []byte("audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	library := &MusicLibrary{Tracks: map[int]*MusicTrack{
		1: {TrackID: 1, PersistentID: "ERRORPID", CloudStatus: "", LocationURL: "file:///truncated", LocationPath: "", LocalExists: false},
	}}
	snapshot := &CloudSnapshot{
		Count: 1, PersistentIDs: []string{"ERRORPID"}, DatabaseIDs: []int64{99},
		CloudStatuses: []string{"error"}, Kinds: []string{"AAC"}, LiveLocations: []string{localPath},
	}
	if err := MergeCloudSnapshot(library, snapshot); err != nil {
		t.Fatal(err)
	}
	track := library.Tracks[1]
	if !track.LocalExists || track.LocationPath != localPath || track.CloudStatus != "error" {
		t.Fatalf("live location was not merged: %+v", track)
	}
}

func TestClassifyAndRecommendBrokenCloudTrack(t *testing.T) {
	track := &MusicTrack{CloudStatus: "removed"}
	state := classifyTrackState(track)
	if state != "broken_cloud" {
		t.Fatalf("state = %s", state)
	}
	match := MatchResult{Confidence: "high", Best: &MatchCandidate{Path: "/backup/song.m4a", Score: 100}}
	recommendation, _ := recommendTrackAction(track, state, MatchResult{Confidence: "none"}, match)
	if recommendation != "restore_candidate" {
		t.Fatalf("recommendation = %s", recommendation)
	}
}

func TestBuildStageRestorePlanUsesCertainBackupWithoutTouchingFiles(t *testing.T) {
	root := t.TempDir()
	mediaRoot := filepath.Join(root, "media")
	backupRoot := filepath.Join(root, "backup")
	if err := os.MkdirAll(mediaRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	sourceRelative := filepath.Join("Artist", "Album", "01 Song.m4a")
	sourcePath := filepath.Join(backupRoot, sourceRelative)
	if err := os.MkdirAll(filepath.Dir(sourcePath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sourcePath, []byte("verified later by ffmpeg"), 0o644); err != nil {
		t.Fatal(err)
	}
	audit := AuditResult{
		Summary: AuditSummary{ReadOnly: true},
		Config:  AuditConfig{MediaRoot: mediaRoot, BackupRoot: backupRoot},
		Tracks: []TrackAudit{{
			Track:          &MusicTrack{PersistentID: "ABC123", Name: "Song"},
			State:          "broken_cloud",
			Recommendation: "restore_candidate",
			BackupMatch: MatchResult{Confidence: "high", Best: &MatchCandidate{
				Path: sourcePath, RelativePath: sourceRelative, Score: 100,
				Reasons: "曲名一致, アルバム一致, 再生時間±1秒",
			}},
			PlaylistMembership: []PlaylistMembership{{PlaylistName: "List", Position: 2}},
		}},
	}
	auditPath := filepath.Join(root, "audit.json")
	data, err := json.Marshal(audit)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(auditPath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(root, "run")
	plan, err := BuildStageRestorePlan(StageRestoreConfig{
		AuditJSON: auditPath, PersistentID: "abc123", OutputDir: output, StagingPlaylist: "staging",
	})
	if err != nil {
		t.Fatal(err)
	}
	canonicalMediaRoot, err := filepath.EvalSymlinks(mediaRoot)
	if err != nil {
		t.Fatal(err)
	}
	wantDestination := filepath.Join(canonicalMediaRoot, sourceRelative)
	if !plan.CopyRequired || plan.SourceKind != "backup" || plan.DestinationPath != wantDestination {
		t.Fatalf("unexpected plan: %+v", plan)
	}
	if _, err := os.Stat(wantDestination); !os.IsNotExist(err) {
		t.Fatalf("planning must not create destination, stat error=%v", err)
	}
	if len(plan.OldMemberships) != 1 || plan.OldMemberships[0].Position != 2 {
		t.Fatalf("playlist membership not preserved in plan: %+v", plan.OldMemberships)
	}
}

func TestSelectCertainRestoreSourceRejectsAmbiguousTrack(t *testing.T) {
	_, _, err := selectCertainRestoreSource(TrackAudit{
		BackupMatch: MatchResult{Confidence: "ambiguous", Best: &MatchCandidate{Path: "/candidate"}},
	})
	if err == nil {
		t.Fatal("ambiguous match must never be selected automatically")
	}
}

func TestSelectCertainRestoreSourcePrefersStrongerBackupMatch(t *testing.T) {
	media := MatchResult{Confidence: "high", Best: &MatchCandidate{
		Path: "/media/other-album.m4a", Score: 80,
		Reasons: "曲名一致, アーティスト一致, 再生時間±1秒",
	}}
	backup := MatchResult{Confidence: "high", Best: &MatchCandidate{
		Path: "/backup/same-album.m4a", Score: 108,
		Reasons: "曲名一致, アルバム一致, アーティスト一致, 曲番号一致, ディスク番号一致, 再生時間±1秒",
	}}
	kind, selected, err := selectCertainRestoreSource(TrackAudit{MediaMatch: media, BackupMatch: backup})
	if err != nil {
		t.Fatal(err)
	}
	if kind != "backup" || selected.Best == nil || selected.Best.Path != backup.Best.Path {
		t.Fatalf("stronger same-album backup was not selected: kind=%s selected=%+v", kind, selected)
	}
}

func TestSelectCertainRestoreSourceRejectsDifferentAlbumNameOnlyMatch(t *testing.T) {
	media := MatchResult{Confidence: "high", Best: &MatchCandidate{
		Path: "/media/different-version.m4a", Score: 80,
		Reasons: "曲名一致, アーティスト一致, 再生時間±1秒",
	}}
	if _, _, err := selectCertainRestoreSource(TrackAudit{MediaMatch: media}); err == nil {
		t.Fatal("same-name match without album agreement must not be restored automatically")
	}
}

func TestCopyFileVerifiedNoOverwrite(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	destination := filepath.Join(root, "nested", "destination")
	if err := os.WriteFile(source, []byte("audio bytes"), 0o640); err != nil {
		t.Fatal(err)
	}
	hash, err := sha256File(source)
	if err != nil {
		t.Fatal(err)
	}
	if err := copyFileVerifiedNoOverwrite(source, destination, hash); err != nil {
		t.Fatal(err)
	}
	if got, err := sha256File(destination); err != nil || got != hash {
		t.Fatalf("copied hash=%s err=%v", got, err)
	}
	if err := copyFileVerifiedNoOverwrite(source, destination, hash); err == nil {
		t.Fatal("existing destination must not be overwritten")
	}
}

func TestParseStagedMusicTrack(t *testing.T) {
	track, err := parseStagedMusicTrack("ABC123\t42\tfile track\tunknown\t/Volumes/Music/song.m4a\tPLAYLIST\n")
	if err != nil {
		t.Fatal(err)
	}
	if track.PersistentID != "ABC123" || track.DatabaseID != 42 || track.Location != "/Volumes/Music/song.m4a" || track.PlaylistID != "PLAYLIST" {
		t.Fatalf("unexpected track: %+v", track)
	}
}

func TestGroupMembershipsPreservesDuplicatePositions(t *testing.T) {
	groups := groupMemberships([]PlaylistMembership{
		{PlaylistName: "B", PlaylistPersistentID: "P2", Position: 9},
		{PlaylistName: "A", PlaylistPersistentID: "P1", Position: 5},
		{PlaylistName: "A", PlaylistPersistentID: "P1", Position: 2},
	})
	if len(groups) != 2 || groups[0].PersistentID != "P1" || !equalIntSlices(groups[0].Positions, []int{2, 5}) {
		t.Fatalf("unexpected groups: %+v", groups)
	}
}

func TestSameReplacementPlanDetectsPlaylistChanges(t *testing.T) {
	a := ReplaceStagedPlan{SchemaVersion: 1, OldPersistentID: "OLD", NewPersistentID: "NEW", ExpectedSHA256: "HASH", StagePlanSHA256: "P", StageResultSHA256: "R", Playlists: []PlaylistReplacementPlan{{PersistentID: "L", CurrentTrackCount: 1, ReplacementCount: 1, OriginalPositions: []int{1}}}}
	b := a
	b.Playlists = append([]PlaylistReplacementPlan(nil), a.Playlists...)
	if !sameReplacementPlan(a, b) {
		t.Fatal("identical plans must match")
	}
	b.Playlists[0].CurrentTrackCount = 2
	if sameReplacementPlan(a, b) {
		t.Fatal("changed playlist state must invalidate dry-run")
	}
}

func TestFileURLPathPreservesLiteralPercent(t *testing.T) {
	tests := map[string]string{
		"file:///Volumes/Music/10%2051%25.m4a":       "/Volumes/Music/10 51%.m4a",
		"file:///Volumes/Music/name%2520literal.m4a": "/Volumes/Music/name%20literal.m4a",
	}
	for raw, want := range tests {
		if got := fileURLPath(raw); got != want {
			t.Errorf("fileURLPath(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestParseDownloadProbeFlagsSkipAndLimit(t *testing.T) {
	cfg, err := parseDownloadProbeFlags([]string{"--plan", "plan.json", "--skip", "10", "--limit", "5"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Skip != 10 || cfg.Limit != 5 {
		t.Fatalf("unexpected range: skip=%d limit=%d", cfg.Skip, cfg.Limit)
	}
}

func fileURLForTest(path string) string {
	return "file://" + strings.ReplaceAll(path, " ", "%20")
}
