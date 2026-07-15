package main

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

var unicodeFold = cases.Fold()

type audioIndex struct {
	byRelativePath map[string][]*AudioFile
	byTitle        map[string][]*AudioFile
}

type trackDescriptor struct {
	Title        string
	Artist       string
	AlbumArtist  string
	Album        string
	TrackNumber  int
	DiscNumber   int
	DurationMS   int64
	Size         int64
	RelativePath string
}

func buildAudioIndex(files []AudioFile) *audioIndex {
	index := &audioIndex{
		byRelativePath: make(map[string][]*AudioFile),
		byTitle:        make(map[string][]*AudioFile),
	}
	for i := range files {
		file := &files[i]
		relative := normalizePath(file.RelativePath)
		index.byRelativePath[relative] = append(index.byRelativePath[relative], file)
		if title := normalizeText(file.Title); title != "" {
			index.byTitle[title] = append(index.byTitle[title], file)
		}
	}
	return index
}

func matchMusicTrack(track *MusicTrack, index *audioIndex, root string) MatchResult {
	descriptor := trackDescriptor{
		Title:       track.Name,
		Artist:      track.Artist,
		AlbumArtist: track.AlbumArtist,
		Album:       track.Album,
		TrackNumber: track.TrackNumber,
		DiscNumber:  track.DiscNumber,
		DurationMS:  track.DurationMS,
		Size:        track.Size,
	}
	if track.LocationPath != "" {
		if relative, err := filepath.Rel(root, track.LocationPath); err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			descriptor.RelativePath = relative
		}
	}
	return findBestMatch(descriptor, index)
}

func matchAudioFile(file *AudioFile, index *audioIndex) MatchResult {
	return findBestMatch(trackDescriptor{
		Title:        file.Title,
		Artist:       file.Artist,
		AlbumArtist:  file.AlbumArtist,
		Album:        file.Album,
		TrackNumber:  file.TrackNumber,
		DiscNumber:   file.DiscNumber,
		DurationMS:   file.DurationMS,
		Size:         file.Size,
		RelativePath: file.RelativePath,
	}, index)
}

func findBestMatch(source trackDescriptor, index *audioIndex) MatchResult {
	seen := make(map[string]struct{})
	var files []*AudioFile
	exactKey := normalizePath(source.RelativePath)
	if exactKey != "" {
		for _, file := range index.byRelativePath[exactKey] {
			files = append(files, file)
			seen[file.Path] = struct{}{}
		}
	}
	if title := normalizeText(source.Title); title != "" {
		for _, file := range index.byTitle[title] {
			if _, exists := seen[file.Path]; exists {
				continue
			}
			files = append(files, file)
			seen[file.Path] = struct{}{}
		}
	}
	if len(files) == 0 {
		return MatchResult{Confidence: "none"}
	}

	candidates := make([]MatchCandidate, 0, len(files))
	for _, file := range files {
		score, reasons := scoreMatch(source, file)
		if score < 35 {
			continue
		}
		candidates = append(candidates, MatchCandidate{
			Path:         file.Path,
			RelativePath: file.RelativePath,
			Score:        score,
			Reasons:      strings.Join(reasons, ", "),
		})
	}
	if len(candidates) == 0 {
		return MatchResult{Confidence: "none"}
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].Score != candidates[j].Score {
			return candidates[i].Score > candidates[j].Score
		}
		return candidates[i].Path < candidates[j].Path
	})

	confidence := "low"
	top := candidates[0]
	exact := exactKey != "" && normalizePath(top.RelativePath) == exactKey
	margin := top.Score
	if len(candidates) > 1 {
		margin -= candidates[1].Score
	}
	if exact && top.Score >= 100 {
		confidence = "exact_path"
	} else if top.Score >= 75 && (len(candidates) == 1 || margin >= 12) {
		confidence = "high"
	} else if top.Score >= 60 {
		confidence = "ambiguous"
	}

	alternatives := candidates[1:]
	if len(alternatives) > 5 {
		alternatives = alternatives[:5]
	}
	return MatchResult{Confidence: confidence, Best: &top, Alternatives: alternatives}
}

func scoreMatch(source trackDescriptor, candidate *AudioFile) (int, []string) {
	score := 0
	var reasons []string
	exactPath := source.RelativePath != "" && normalizePath(source.RelativePath) == normalizePath(candidate.RelativePath)
	if exactPath {
		score += 100
		reasons = append(reasons, "相対パス一致")
	}

	titleSource := normalizeText(source.Title)
	titleCandidate := normalizeText(candidate.Title)
	if titleSource != "" && titleCandidate != "" {
		if titleSource == titleCandidate {
			score += 35
			reasons = append(reasons, "曲名一致")
		} else if !exactPath {
			return 0, []string{"曲名不一致"}
		} else {
			score -= 20
			reasons = append(reasons, "曲名不一致")
		}
	}
	if equalNonEmpty(source.Album, candidate.Album) {
		score += 20
		reasons = append(reasons, "アルバム一致")
	}
	if equalNonEmpty(source.Artist, candidate.Artist) {
		score += 15
		reasons = append(reasons, "アーティスト一致")
	}
	if equalNonEmpty(source.AlbumArtist, candidate.AlbumArtist) {
		score += 10
		reasons = append(reasons, "アルバムアーティスト一致")
	} else if crossArtistMatch(source, candidate) {
		score += 5
		reasons = append(reasons, "アーティスト交差一致")
	}
	if source.TrackNumber > 0 && candidate.TrackNumber > 0 && source.TrackNumber == candidate.TrackNumber {
		score += 8
		reasons = append(reasons, "曲番号一致")
	}
	if source.DiscNumber > 0 && candidate.DiscNumber > 0 && source.DiscNumber == candidate.DiscNumber {
		score += 5
		reasons = append(reasons, "ディスク番号一致")
	}
	if source.DurationMS > 0 && candidate.DurationMS > 0 {
		difference := source.DurationMS - candidate.DurationMS
		if difference < 0 {
			difference = -difference
		}
		switch {
		case difference <= 1000:
			score += 20
			reasons = append(reasons, "再生時間±1秒")
		case difference <= 2500:
			score += 15
			reasons = append(reasons, "再生時間±2.5秒")
		case difference <= 5000:
			score += 5
			reasons = append(reasons, "再生時間±5秒")
		}
	}
	if source.Size > 0 && candidate.Size > 0 && source.Size == candidate.Size {
		score += 5
		reasons = append(reasons, "サイズ一致")
	}
	if source.RelativePath != "" && normalizeText(fileStem(source.RelativePath)) == normalizeText(fileStem(candidate.RelativePath)) {
		score += 5
		reasons = append(reasons, "ファイル名一致")
	}
	return score, reasons
}

func crossArtistMatch(source trackDescriptor, candidate *AudioFile) bool {
	valuesA := []string{normalizeText(source.Artist), normalizeText(source.AlbumArtist)}
	valuesB := []string{normalizeText(candidate.Artist), normalizeText(candidate.AlbumArtist)}
	for _, a := range valuesA {
		if a == "" {
			continue
		}
		for _, b := range valuesB {
			if a == b && b != "" {
				return true
			}
		}
	}
	return false
}

func equalNonEmpty(a, b string) bool {
	normalizedA := normalizeText(a)
	normalizedB := normalizeText(b)
	return normalizedA != "" && normalizedA == normalizedB
}

func normalizeText(value string) string {
	value = norm.NFKC.String(value)
	value = unicodeFold.String(value)
	return strings.Join(strings.Fields(value), " ")
}

func normalizePath(value string) string {
	if value == "" {
		return ""
	}
	value = filepath.ToSlash(filepath.Clean(value))
	return normalizeText(value)
}

func fileStem(path string) string {
	base := filepath.Base(path)
	return strings.TrimSuffix(base, filepath.Ext(base))
}

func describeMatch(result MatchResult) string {
	if result.Best == nil {
		return "一致なし"
	}
	return fmt.Sprintf("%s score=%d %s", result.Confidence, result.Best.Score, result.Best.RelativePath)
}
