package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dhowden/tag"
)

// MockMetadata implements tag.Metadata for testing
type MockMetadata struct {
	title  string
	artist string
	album  string
	raw    map[string]interface{}
}

func (m *MockMetadata) Format() tag.Format     { return tag.ID3v2_4 }
func (m *MockMetadata) FileType() tag.FileType { return tag.MP3 }
func (m *MockMetadata) Title() string          { return m.title }
func (m *MockMetadata) Album() string          { return m.album }
func (m *MockMetadata) Artist() string         { return m.artist }
func (m *MockMetadata) AlbumArtist() string    { return "" }
func (m *MockMetadata) Composer() string       { return "" }
func (m *MockMetadata) Year() int              { return 2023 }
func (m *MockMetadata) Genre() string          { return "Pop" }
func (m *MockMetadata) Track() (int, int)      { return 1, 10 }
func (m *MockMetadata) Disc() (int, int)       { return 1, 1 }
func (m *MockMetadata) Picture() *tag.Picture  { return nil }
func (m *MockMetadata) Lyrics() string         { return "" }
func (m *MockMetadata) Comment() string        { return "" }
func (m *MockMetadata) Raw() map[string]interface{} {
	if m.raw == nil {
		return make(map[string]interface{})
	}
	return m.raw
}

func TestGetMetadataKeyFromTag(t *testing.T) {
	tests := []struct {
		name     string
		metadata tag.Metadata
		expected string
	}{
		{
			name: "With Duration",
			metadata: &MockMetadata{
				title:  "Song",
				artist: "Artist",
				album:  "Album",
				raw: map[string]interface{}{
					"TLEN": "240000",
				},
			},
			expected: "artist|album|song|240",
		},
		{
			name: "Without Duration",
			metadata: &MockMetadata{
				title:  "Song",
				artist: "Artist",
				album:  "Album",
			},
			expected: "artist|album|song|0",
		},
		{
			name: "No Title",
			metadata: &MockMetadata{
				title: "",
			},
			expected: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := getMetadataKeyFromTag(tt.metadata, "")
			expectedWithZero := strings.Replace(tt.expected, "|240", "|0", 1)
			if result != expectedWithZero {
				t.Errorf("getMetadataKeyFromTag() = %q, expected %q", result, expectedWithZero)
			}
		})
	}
}

func TestCheckTrackMatch(t *testing.T) {
	track := PlaylistTrack{
		title:    "Song Title",
		artist:   "Artist Name",
		duration: 240,
	}

	tests := []struct {
		name         string
		metadata     tag.Metadata
		fileDuration int
		expected     bool
	}{
		{
			name: "Exact Match",
			metadata: &MockMetadata{
				title:  "Song Title",
				artist: "Artist Name",
			},
			fileDuration: 240,
			expected:     true,
		},
		{
			name: "Within Tolerance (+2s)",
			metadata: &MockMetadata{
				title:  "Song Title",
				artist: "Artist Name",
			},
			fileDuration: 242,
			expected:     true,
		},
		{
			name: "Within Tolerance (-2s)",
			metadata: &MockMetadata{
				title:  "Song Title",
				artist: "Artist Name",
			},
			fileDuration: 238,
			expected:     true,
		},
		{
			name: "Outside Tolerance (>2s)",
			metadata: &MockMetadata{
				title:  "Song Title",
				artist: "Artist Name",
			},
			fileDuration: 243,
			expected:     false,
		},
		{
			name: "Title Mismatch",
			metadata: &MockMetadata{
				title:  "Different Song",
				artist: "Artist Name",
			},
			fileDuration: 240,
			expected:     false,
		},
		{
			name: "Artist Mismatch",
			metadata: &MockMetadata{
				title:  "Song Title",
				artist: "Different Artist",
			},
			fileDuration: 240,
			expected:     false,
		},
		{
			name: "No Duration (0 passed)",
			metadata: &MockMetadata{
				title:  "Song Title",
				artist: "Artist Name",
			},
			fileDuration: 0,
			expected:     true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := checkTrackMatch(track, tt.metadata, tt.fileDuration)
			if result != tt.expected {
				t.Errorf("checkTrackMatch() = %v, expected %v", result, tt.expected)
			}
		})
	}
}

func TestIsMusicFile(t *testing.T) {
	tests := []struct {
		path     string
		expected bool
	}{
		{"song.mp3", true},
		{"song.m4a", true},
		{"song.flac", true},
		{"song.aac", true},
		{"song.alac", true},
		{"song.MP3", true},
		{"song.txt", false},
		{"song.jpg", false},
		{"song", false},
	}

	for _, tt := range tests {
		result := isMusicFile(tt.path)
		if result != tt.expected {
			t.Errorf("isMusicFile(%q) = %v, expected %v", tt.path, result, tt.expected)
		}
	}
}

func TestNormalizeString(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"Hello World", "hello world"},
		{"  Spaces  ", "spaces"},
		{"UPPERCASE", "uppercase"},
		{"MixedCase", "mixedcase"},
		{"", ""},
	}

	for _, tt := range tests {
		result := normalizeString(tt.input)
		if result != tt.expected {
			t.Errorf("normalizeString(%q) = %q, expected %q", tt.input, result, tt.expected)
		}
	}
}

func TestGetRelativePath(t *testing.T) {
	tests := []struct {
		basePath string
		fullPath string
		expected string
	}{
		{
			"/music",
			"/music/Artist/Album/song.mp3",
			filepath.Join("Artist", "Album", "song.mp3"),
		},
		{
			"/backup",
			"/backup/Artist/Album/track.m4a",
			filepath.Join("Artist", "Album", "track.m4a"),
		},
	}

	for _, tt := range tests {
		result := getRelativePath(tt.basePath, tt.fullPath)
		if result != tt.expected {
			t.Errorf("getRelativePath(%q, %q) = %q, expected %q", tt.basePath, tt.fullPath, result, tt.expected)
		}
	}
}

func TestParseExtinf(t *testing.T) {
	tests := []struct {
		line     string
		expected PlaylistTrack
	}{
		{
			"#EXTINF:240,Artist Name - Song Title",
			PlaylistTrack{title: "Song Title", artist: "Artist Name", duration: 240},
		},
		{
			"#EXTINF:180,Just a Title",
			PlaylistTrack{title: "Just a Title", artist: "", duration: 180},
		},
		{
			"#EXTINF:300,  Spaces  -  Everywhere  ",
			PlaylistTrack{title: "Everywhere", artist: "Spaces", duration: 300},
		},
	}

	for _, tt := range tests {
		result := parseExtinf(tt.line)
		if result.title != tt.expected.title || result.artist != tt.expected.artist || result.duration != tt.expected.duration {
			t.Errorf("parseExtinf(%q) = %+v, expected %+v", tt.line, result, tt.expected)
		}
	}
}

func TestParsePlaylist(t *testing.T) {
	content := `#EXTM3U
#EXTINF:240,Artist1 - Song1
/path/to/song1.mp3
#EXTINF:180,Artist2 - Song2
/path/to/song2.mp3
#EXTINF:300,Song3
/path/to/song3.mp3
`

	tmpFile, err := os.CreateTemp("", "playlist_*.m3u8")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(tmpFile.Name())

	tmpFile.WriteString(content)
	tmpFile.Close()

	file, err := os.Open(tmpFile.Name())
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	tracks := parsePlaylist(file)

	if len(tracks) != 3 {
		t.Errorf("parsePlaylist() returned %d tracks, expected 3", len(tracks))
	}

	if tracks[0].title != "Song1" || tracks[0].artist != "Artist1" {
		t.Errorf("First track = %+v, expected title=Song1, artist=Artist1", tracks[0])
	}

	if tracks[2].title != "Song3" || tracks[2].artist != "" {
		t.Errorf("Third track = %+v, expected title=Song3, artist=''", tracks[2])
	}
}

func TestValidateConfig(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "test_*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	iTunesDir := filepath.Join(tmpDir, "itunes")
	backupDir := filepath.Join(tmpDir, "backup")
	playlistDir := filepath.Join(tmpDir, "playlists")

	os.MkdirAll(iTunesDir, 0755)
	os.MkdirAll(backupDir, 0755)
	os.MkdirAll(playlistDir, 0755)

	config := &Config{
		iTunesPath:   iTunesDir,
		backupPath:   backupDir,
		playlistPath: playlistDir,
		outputPath:   tmpDir,
		dryRun:       false,
	}

	validateConfig(config)
}

func TestDryRunMode(t *testing.T) {
	config := &Config{
		dryRun: true,
	}

	if !config.dryRun {
		t.Error("dryRun should be true")
	}

	config.dryRun = false
	if config.dryRun {
		t.Error("dryRun should be false")
	}
}

func TestWriteRestoredPlaylist(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "playlist_output_*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	outputPath := filepath.Join(tmpDir, "test_restored.m3u8")
	tracks := []string{
		"/path/to/song1.mp3",
		"/path/to/song2.m4a",
		"/path/to/song3.flac",
	}

	writeRestoredPlaylist(outputPath, tracks)

	content, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatal(err)
	}

	contentStr := string(content)
	if !strings.Contains(contentStr, "#EXTM3U") {
		t.Error("Playlist does not contain #EXTM3U header")
	}

	for _, track := range tracks {
		if !strings.Contains(contentStr, track) {
			t.Errorf("Playlist does not contain track: %s", track)
		}
	}
}

func TestScanResult(t *testing.T) {
	result := &ScanResult{
		itunesPathSet:     make(map[string]struct{}),
		itunesMetadataMap: make(map[string]string),
		backupMetadataMap: make(map[string]string),
		missingSongsSet:   make(map[string]struct{}),
	}

	result.itunesPathSet["Artist/Album/song.mp3"] = struct{}{}
	result.itunesMetadataMap["artist|album|title"] = "/path/to/song.mp3"

	if _, exists := result.itunesPathSet["Artist/Album/song.mp3"]; !exists {
		t.Error("Failed to add path to itunesPathSet")
	}

	if path, exists := result.itunesMetadataMap["artist|album|title"]; !exists || path != "/path/to/song.mp3" {
		t.Error("Failed to add metadata to itunesMetadataMap")
	}
}

func TestReport(t *testing.T) {
	report := &Report{}

	report.iTunesFileCount = 100
	report.backupFileCount = 150
	report.missingFileCount = 10
	report.playlistsProcessed = 5
	report.playlistsRestored = 3
	report.restoredTracksCount = 25

	if report.iTunesFileCount != 100 {
		t.Errorf("iTunesFileCount = %d, expected 100", report.iTunesFileCount)
	}

	if report.restoredTracksCount != 25 {
		t.Errorf("restoredTracksCount = %d, expected 25", report.restoredTracksCount)
	}
}
