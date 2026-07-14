package main

import (
	"bufio"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dhowden/tag"
	"github.com/hcl/audioduration"
)

const (
	DefaultITunesPath   = "/Volumes/2TB HDD/Music/Music/"
	DefaultBackupPath   = "/Users/shinderumanm/Desktop/backup_music/"
	DefaultPlaylistPath = "/Users/shinderumanm/Desktop/playlists/"
	DefaultOutputPath   = "/Users/shinderumanm/Desktop/restoration_output/"

	DurationTolerance = 2.0 // Seconds
)

type Config struct {
	iTunesPath   string
	backupPath   string
	playlistPath string
	outputPath   string
	dryRun       bool
}

type ScanResult struct {
	itunesPathSet     map[string]struct{}
	itunesMetadataMap map[string]string
	backupMetadataMap map[string]string
	missingSongsSet   map[string]struct{}
}

type PlaylistTrack struct {
	title    string
	artist   string
	duration int
}

type Report struct {
	startTime           time.Time
	iTunesFileCount     int
	backupFileCount     int
	missingFileCount    int
	playlistsProcessed  int
	playlistsRestored   int
	restoredTracksCount int
}

func main() {
	config := parseFlags()
	validateConfig(config)

	report := &Report{startTime: time.Now()}

	fmt.Println("=== iTunes Library Restoration Tool ===")
	if config.dryRun {
		fmt.Println("*** DRY RUN MODE: ファイルは書き込まれません ***")
	}
	fmt.Println()

	scanResult := scanLibraries(config, report)
	processPlaylists(config, scanResult, report)
	generateReport(config, report)

	fmt.Println()
	if config.dryRun {
		fmt.Println("DRY RUN が完了いたしました（ファイルは書き込まれておりません）")
	} else {
		fmt.Println("処理が完了いたしました")
		fmt.Printf("レポート: %s\n", filepath.Join(config.outputPath, "restoration_report.txt"))
	}
}

func parseFlags() *Config {
	config := &Config{}
	flag.StringVar(&config.iTunesPath, "itunes-path", DefaultITunesPath, "iTunes music folder path")
	flag.StringVar(&config.backupPath, "backup-path", DefaultBackupPath, "Backup music folder path")
	flag.StringVar(&config.playlistPath, "playlist-path", DefaultPlaylistPath, "Playlist folder path")
	flag.StringVar(&config.outputPath, "output-path", DefaultOutputPath, "Output folder path")
	flag.BoolVar(&config.dryRun, "dry-run", false, "Dry run mode (no files will be written)")
	flag.Parse()
	return config
}

func validateConfig(config *Config) {
	if _, err := os.Stat(config.iTunesPath); os.IsNotExist(err) {
		fmt.Printf("エラー: iTunes path が存在しません: %s\n", config.iTunesPath)
		os.Exit(1)
	}
	if _, err := os.Stat(config.backupPath); os.IsNotExist(err) {
		fmt.Printf("エラー: Backup path が存在しません: %s\n", config.backupPath)
		os.Exit(1)
	}
	if _, err := os.Stat(config.playlistPath); os.IsNotExist(err) {
		fmt.Printf("エラー: Playlist path が存在しません: %s\n", config.playlistPath)
		os.Exit(1)
	}
}

func scanLibraries(config *Config, report *Report) *ScanResult {
	result := &ScanResult{
		itunesPathSet:     make(map[string]struct{}),
		itunesMetadataMap: make(map[string]string),
		backupMetadataMap: make(map[string]string),
		missingSongsSet:   make(map[string]struct{}),
	}

	fmt.Println("フェーズ1: iTunesライブラリをスキャン中...")
	scanITunesLibrary(config.iTunesPath, result, report)
	fmt.Printf("  iTunes: %d ファイル\n", report.iTunesFileCount)

	fmt.Println("フェーズ2: バックアップをスキャン中...")
	scanBackupLibrary(config.backupPath, config.iTunesPath, result, report)
	fmt.Printf("  バックアップ: %d ファイル\n", report.backupFileCount)
	fmt.Printf("  欠損楽曲: %d ファイル\n", report.missingFileCount)

	return result
}

func scanITunesLibrary(iTunesPath string, result *ScanResult, report *Report) {
	filepath.Walk(iTunesPath, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() {
			return nil
		}
		if !isMusicFile(path) {
			return nil
		}

		report.iTunesFileCount++

		relPath := getRelativePath(iTunesPath, path)
		result.itunesPathSet[relPath] = struct{}{}

		metadataKey := extractMetadataKey(path)
		if metadataKey != "" {
			result.itunesMetadataMap[metadataKey] = path
		}

		return nil
	})
}

func scanBackupLibrary(backupPath, iTunesPath string, result *ScanResult, report *Report) {
	missingCandidates := []string{}

	filepath.Walk(backupPath, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() {
			return nil
		}
		if !isMusicFile(path) {
			return nil
		}

		report.backupFileCount++

		relPath := getRelativePath(backupPath, path)
		if _, exists := result.itunesPathSet[relPath]; !exists {
			missingCandidates = append(missingCandidates, path)
		}

		metadataKey := extractMetadataKey(path)
		if metadataKey != "" {
			result.backupMetadataMap[metadataKey] = path
		}

		return nil
	})

	for _, candidatePath := range missingCandidates {
		metadataKey := extractMetadataKey(candidatePath)
		if metadataKey == "" {
			continue
		}

		if _, exists := result.itunesMetadataMap[metadataKey]; !exists {
			result.missingSongsSet[candidatePath] = struct{}{}
			report.missingFileCount++
		}
	}
}

func processPlaylists(config *Config, scanResult *ScanResult, report *Report) {
	fmt.Println("フェーズ3: プレイリストを処理中...")

	outputDir := filepath.Join(config.outputPath, "restored_playlists")
	if !config.dryRun {
		os.MkdirAll(outputDir, 0755)
	}

	filepath.Walk(config.playlistPath, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() {
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(path), ".m3u8") {
			return nil
		}

		report.playlistsProcessed++
		processPlaylistFile(path, outputDir, config.dryRun, scanResult, report)

		return nil
	})

	fmt.Printf("  処理したプレイリスト: %d\n", report.playlistsProcessed)
	fmt.Printf("  復元したプレイリスト: %d\n", report.playlistsRestored)
}

func processPlaylistFile(playlistPath, outputDir string, dryRun bool, scanResult *ScanResult, report *Report) {
	file, err := os.Open(playlistPath)
	if err != nil {
		return
	}
	defer file.Close()

	tracks := parsePlaylist(file)
	restoredTracks := findRestoredTracks(tracks, scanResult)

	if len(restoredTracks) == 0 {
		return
	}

	baseName := filepath.Base(playlistPath)
	baseName = strings.TrimSuffix(baseName, filepath.Ext(baseName))
	outputPath := filepath.Join(outputDir, baseName+"_Restored.m3u8")

	if dryRun {
		fmt.Printf("  [DRY RUN] 作成予定: %s (%d 曲)\n", outputPath, len(restoredTracks))
	} else {
		writeRestoredPlaylist(outputPath, restoredTracks)
	}

	report.playlistsRestored++
	report.restoredTracksCount += len(restoredTracks)
}

func parsePlaylist(file *os.File) []PlaylistTrack {
	tracks := []PlaylistTrack{}
	scanner := bufio.NewScanner(file)

	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "#EXTINF:") {
			continue
		}

		track := parseExtinf(line)
		if track.title != "" {
			tracks = append(tracks, track)
		}
	}

	return tracks
}

func parseExtinf(line string) PlaylistTrack {
	track := PlaylistTrack{}

	line = strings.TrimPrefix(line, "#EXTINF:")
	parts := strings.SplitN(line, ",", 2)
	if len(parts) < 2 {
		return track
	}

	fmt.Sscanf(parts[0], "%d", &track.duration)

	info := parts[1]
	if strings.Contains(info, " - ") {
		artistTitle := strings.SplitN(info, " - ", 2)
		if len(artistTitle) == 2 {
			track.artist = strings.TrimSpace(artistTitle[0])
			track.title = strings.TrimSpace(artistTitle[1])
		}
	} else {
		track.title = strings.TrimSpace(info)
	}

	return track
}

func findRestoredTracks(tracks []PlaylistTrack, scanResult *ScanResult) []string {
	restoredPaths := []string{}

	for _, track := range tracks {
		for backupPath := range scanResult.missingSongsSet {
			if matchesTrack(backupPath, track, scanResult) {
				restoredPaths = append(restoredPaths, backupPath)
				break
			}
		}
	}

	return restoredPaths
}

func matchesTrack(filePath string, track PlaylistTrack, scanResult *ScanResult) bool {
	file, err := os.Open(filePath)
	if err != nil {
		return false
	}
	defer file.Close()

	metadata, err := tag.ReadFrom(file)
	if err != nil {
		return false
	}

	duration, err := calculateDuration(filePath)
	durationSec := 0
	if err == nil {
		durationSec = int(math.Round(duration))
	}

	return checkTrackMatch(track, metadata, durationSec)
}

func calculateDuration(path string) (float64, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()

	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".mp3":
		return audioduration.Mp3(f)
	case ".m4a", ".mp4", ".aac", ".alac":
		return audioduration.Mp4(f)
	case ".flac":
		return audioduration.FLAC(f)
	default:
		return 0, fmt.Errorf("unsupported format: %s", ext)
	}
}

func checkTrackMatch(track PlaylistTrack, metadata tag.Metadata, fileDuration int) bool {
	titleMatch := strings.EqualFold(normalizeString(metadata.Title()), normalizeString(track.title))
	artistMatch := track.artist == "" || strings.EqualFold(normalizeString(metadata.Artist()), normalizeString(track.artist))
	durationMatch := true
	if fileDuration > 0 && track.duration > 0 {
		diff := math.Abs(float64(fileDuration - track.duration))
		durationMatch = diff <= DurationTolerance
	}

	return titleMatch && artistMatch && durationMatch
}

func writeRestoredPlaylist(outputPath string, tracks []string) {
	file, err := os.Create(outputPath)
	if err != nil {
		return
	}
	defer file.Close()

	writer := bufio.NewWriter(file)
	writer.WriteString("#EXTM3U\n")

	for _, trackPath := range tracks {
		writer.WriteString(trackPath + "\n")
	}

	writer.Flush()
}

func generateReport(config *Config, report *Report) {
	fmt.Println("フェーズ4: レポートを生成中...")

	if config.dryRun {
		printReportToConsole(report)
		fmt.Println("\n[DRY RUN] レポートファイルは作成されません")
		return
	}

	os.MkdirAll(config.outputPath, 0755)
	reportPath := filepath.Join(config.outputPath, "restoration_report.txt")

	file, err := os.Create(reportPath)
	if err != nil {
		fmt.Printf("エラー: レポート生成に失敗しました: %v\n", err)
		return
	}
	defer file.Close()

	writer := bufio.NewWriter(file)

	writer.WriteString("=== iTunes Library Restoration Report ===\n\n")
	fmt.Fprintf(writer, "処理日時: %s\n", report.startTime.Format("2006-01-02 15:04:05"))
	fmt.Fprintf(writer, "処理時間: %s\n\n", time.Since(report.startTime).Round(time.Second))

	writer.WriteString("--- スキャン結果 ---\n")
	fmt.Fprintf(writer, "iTunesライブラリ: %d ファイル\n", report.iTunesFileCount)
	fmt.Fprintf(writer, "バックアップ: %d ファイル\n", report.backupFileCount)
	fmt.Fprintf(writer, "欠損楽曲: %d ファイル\n\n", report.missingFileCount)

	writer.WriteString("--- プレイリスト復旧結果 ---\n")
	fmt.Fprintf(writer, "処理したプレイリスト: %d\n", report.playlistsProcessed)
	fmt.Fprintf(writer, "復元したプレイリスト: %d\n", report.playlistsRestored)
	fmt.Fprintf(writer, "復元した楽曲数: %d\n", report.restoredTracksCount)

	writer.Flush()
}

func printReportToConsole(report *Report) {
	fmt.Println("\n=== iTunes Library Restoration Report ===")
	fmt.Printf("処理日時: %s\n", report.startTime.Format("2006-01-02 15:04:05"))
	fmt.Printf("処理時間: %s\n\n", time.Since(report.startTime).Round(time.Second))

	fmt.Println("--- スキャン結果 ---")
	fmt.Printf("iTunesライブラリ: %d ファイル\n", report.iTunesFileCount)
	fmt.Printf("バックアップ: %d ファイル\n", report.backupFileCount)
	fmt.Printf("欠損楽曲: %d ファイル\n\n", report.missingFileCount)

	fmt.Println("--- プレイリスト復旧結果 ---")
	fmt.Printf("処理したプレイリスト: %d\n", report.playlistsProcessed)
	fmt.Printf("復元したプレイリスト: %d\n", report.playlistsRestored)
	fmt.Printf("復元した楽曲数: %d\n", report.restoredTracksCount)
}

func isMusicFile(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".mp3" || ext == ".m4a" || ext == ".flac" || ext == ".aac" || ext == ".alac"
}

func getRelativePath(basePath, fullPath string) string {
	relPath, err := filepath.Rel(basePath, fullPath)
	if err != nil {
		return ""
	}

	parts := strings.Split(relPath, string(filepath.Separator))
	if len(parts) >= 3 {
		return filepath.Join(parts[len(parts)-3:]...)
	}
	return relPath
}

func extractMetadataKey(path string) string {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()

	metadata, err := tag.ReadFrom(file)
	if err != nil {
		return ""
	}

	return getMetadataKeyFromTag(metadata, path)
}

func getMetadataKeyFromTag(metadata tag.Metadata, path string) string {
	artist := normalizeString(metadata.Artist())
	album := normalizeString(metadata.Album())
	title := normalizeString(metadata.Title())

	durationSec := 0
	if path != "" {
		duration, err := calculateDuration(path)
		if err == nil {
			durationSec = int(math.Round(duration))
		}
	} else {
	}

	if title == "" {
		return ""
	}

	return fmt.Sprintf("%s|%s|%s|%d", artist, album, title, durationSec)
}

func normalizeString(s string) string {
	s = strings.ToLower(s)
	s = strings.TrimSpace(s)
	return s
}
