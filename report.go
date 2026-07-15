package main

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"html/template"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

func WriteAuditReports(outputDir string, result AuditResult, mediaFiles, backupFiles []AudioFile) error {
	writers := []struct {
		name  string
		value any
	}{
		{"summary.json", result.Summary},
		{"audit.json", result},
		{"media-files.json", mediaFiles},
		{"backup-files.json", backupFiles},
		{"android-playlists.json", result.AndroidPlaylists},
	}
	for _, item := range writers {
		if err := writeJSONAtomic(filepath.Join(outputDir, item.name), item.value); err != nil {
			return err
		}
	}
	if err := writeTrackCSV(filepath.Join(outputDir, "music-tracks.csv"), result.Tracks, false); err != nil {
		return err
	}
	if err := writeTrackCSV(filepath.Join(outputDir, "issues.csv"), result.Tracks, true); err != nil {
		return err
	}
	if err := writePathComparisonCSV(filepath.Join(outputDir, "backup-vs-media.csv"), result.PathComparisons); err != nil {
		return err
	}
	if err := writePlaylistImpactCSV(filepath.Join(outputDir, "playlist-impact.csv"), result.Tracks); err != nil {
		return err
	}
	return writeHTMLReport(filepath.Join(outputDir, "report.html"), result)
}

func writeJSONAtomic(path string, value any) error {
	temporary := path + ".tmp"
	file, err := os.Create(temporary)
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(file)
	encoder.SetIndent("", "  ")
	encoder.SetEscapeHTML(false)
	encodeErr := encoder.Encode(value)
	closeErr := file.Close()
	if encodeErr != nil {
		_ = os.Remove(temporary)
		return encodeErr
	}
	if closeErr != nil {
		_ = os.Remove(temporary)
		return closeErr
	}
	if err := os.Rename(temporary, path); err != nil {
		_ = os.Remove(temporary)
		return err
	}
	return nil
}

func writeTrackCSV(path string, tracks []TrackAudit, issuesOnly bool) error {
	return writeCSVAtomic(path, func(writer *csv.Writer) error {
		header := []string{
			"track_id", "persistent_id", "database_id", "name", "artist", "album_artist", "album",
			"duration_ms", "disc_number", "track_number", "cloud_status", "track_type", "location",
			"local_exists", "state", "recommendation", "reason", "media_match", "media_score",
			"backup_match", "backup_score", "playlist_count",
		}
		if err := writer.Write(header); err != nil {
			return err
		}
		for _, audit := range tracks {
			if issuesOnly && audit.Recommendation == "none" {
				continue
			}
			track := audit.Track
			mediaPath, mediaScore := bestMatchFields(audit.MediaMatch)
			backupPath, backupScore := bestMatchFields(audit.BackupMatch)
			record := []string{
				strconv.Itoa(track.TrackID), track.PersistentID, strconv.FormatInt(track.DatabaseID, 10), track.Name,
				track.Artist, track.AlbumArtist, track.Album, strconv.FormatInt(track.DurationMS, 10),
				strconv.Itoa(track.DiscNumber), strconv.Itoa(track.TrackNumber), track.CloudStatus, track.TrackType,
				track.LocationPath, strconv.FormatBool(track.LocalExists), audit.State, audit.Recommendation, audit.Reason,
				mediaPath, strconv.Itoa(mediaScore), backupPath, strconv.Itoa(backupScore), strconv.Itoa(len(audit.PlaylistMembership)),
			}
			if err := writer.Write(record); err != nil {
				return err
			}
		}
		return nil
	})
}

func writePathComparisonCSV(path string, comparisons []PathComparison) error {
	return writeCSVAtomic(path, func(writer *csv.Writer) error {
		if err := writer.Write([]string{"backup_relative_path", "backup_path", "exact_path_in_media", "equivalent_confidence", "equivalent_path", "score", "reasons"}); err != nil {
			return err
		}
		for _, comparison := range comparisons {
			bestPath, bestScore := bestMatchFields(comparison.EquivalentInMedia)
			reasons := ""
			if comparison.EquivalentInMedia.Best != nil {
				reasons = comparison.EquivalentInMedia.Best.Reasons
			}
			if err := writer.Write([]string{
				comparison.BackupRelativePath, comparison.BackupPath, strconv.FormatBool(comparison.ExactPathInMedia),
				comparison.EquivalentInMedia.Confidence, bestPath, strconv.Itoa(bestScore), reasons,
			}); err != nil {
				return err
			}
		}
		return nil
	})
}

func writePlaylistImpactCSV(path string, tracks []TrackAudit) error {
	return writeCSVAtomic(path, func(writer *csv.Writer) error {
		if err := writer.Write([]string{"track_persistent_id", "track_name", "state", "recommendation", "playlist_name", "playlist_persistent_id", "position"}); err != nil {
			return err
		}
		for _, audit := range tracks {
			if audit.Recommendation == "none" {
				continue
			}
			for _, membership := range audit.PlaylistMembership {
				if err := writer.Write([]string{
					audit.Track.PersistentID, audit.Track.Name, audit.State, audit.Recommendation,
					membership.PlaylistName, membership.PlaylistPersistentID, strconv.Itoa(membership.Position),
				}); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func writeCSVAtomic(path string, write func(*csv.Writer) error) error {
	temporary := path + ".tmp"
	file, err := os.Create(temporary)
	if err != nil {
		return err
	}
	if _, err := file.Write([]byte{0xEF, 0xBB, 0xBF}); err != nil {
		_ = file.Close()
		_ = os.Remove(temporary)
		return err
	}
	writer := csv.NewWriter(file)
	writeErr := write(writer)
	writer.Flush()
	if writeErr == nil {
		writeErr = writer.Error()
	}
	closeErr := file.Close()
	if writeErr != nil {
		_ = os.Remove(temporary)
		return writeErr
	}
	if closeErr != nil {
		_ = os.Remove(temporary)
		return closeErr
	}
	if err := os.Rename(temporary, path); err != nil {
		_ = os.Remove(temporary)
		return err
	}
	return nil
}

func bestMatchFields(result MatchResult) (string, int) {
	if result.Best == nil {
		return "", 0
	}
	return result.Best.Path, result.Best.Score
}

type reportCount struct {
	Name  string
	Count int
}

type reportView struct {
	GeneratedAt          time.Time
	Summary              AuditSummary
	StateCounts          []reportCount
	RecommendationCounts []reportCount
	CloudCounts          []reportCount
	Issues               []TrackAudit
	IssueTotal           int
	InputHashes          map[string]string
}

func writeHTMLReport(path string, result AuditResult) error {
	issues := make([]TrackAudit, 0)
	for _, audit := range result.Tracks {
		if audit.Recommendation != "none" {
			issues = append(issues, audit)
		}
	}
	sort.Slice(issues, func(i, j int) bool {
		pi := recommendationPriority(issues[i].Recommendation)
		pj := recommendationPriority(issues[j].Recommendation)
		if pi != pj {
			return pi < pj
		}
		if issues[i].Track.Album != issues[j].Track.Album {
			return issues[i].Track.Album < issues[j].Track.Album
		}
		return issues[i].Track.TrackNumber < issues[j].Track.TrackNumber
	})
	visible := issues
	if len(visible) > 1000 {
		visible = visible[:1000]
	}
	view := reportView{
		GeneratedAt:          time.Now(),
		Summary:              result.Summary,
		StateCounts:          sortedCounts(result.Summary.TrackStates),
		RecommendationCounts: sortedCounts(result.Summary.Recommendations),
		CloudCounts:          sortedCounts(result.Summary.CloudStatuses),
		Issues:               visible,
		IssueTotal:           len(issues),
		InputHashes:          result.InputSHA256,
	}

	tmpl, err := template.New("report").Funcs(template.FuncMap{
		"match": describeMatch,
		"joinPlaylists": func(items []PlaylistMembership) string {
			names := make([]string, 0, len(items))
			for _, item := range items {
				names = append(names, fmt.Sprintf("%s (#%d)", item.PlaylistName, item.Position))
			}
			return strings.Join(names, ", ")
		},
	}).Parse(reportHTMLTemplate)
	if err != nil {
		return err
	}
	temporary := path + ".tmp"
	file, err := os.Create(temporary)
	if err != nil {
		return err
	}
	executeErr := tmpl.Execute(file, view)
	closeErr := file.Close()
	if executeErr != nil {
		_ = os.Remove(temporary)
		return executeErr
	}
	if closeErr != nil {
		_ = os.Remove(temporary)
		return closeErr
	}
	if err := os.Rename(temporary, path); err != nil {
		_ = os.Remove(temporary)
		return err
	}
	return nil
}

func sortedCounts(values map[string]int) []reportCount {
	counts := make([]reportCount, 0, len(values))
	for name, count := range values {
		counts = append(counts, reportCount{Name: name, Count: count})
	}
	sort.Slice(counts, func(i, j int) bool {
		if counts[i].Count != counts[j].Count {
			return counts[i].Count > counts[j].Count
		}
		return counts[i].Name < counts[j].Name
	})
	return counts
}

func recommendationPriority(value string) int {
	switch value {
	case "unrecoverable_from_sources":
		return 0
	case "restore_candidate":
		return 1
	case "manual_review":
		return 2
	case "relink_or_restore":
		return 3
	case "needs_download_probe":
		return 4
	default:
		return 5
	}
}

const reportHTMLTemplate = `<!doctype html>
<html lang="ja"><head><meta charset="utf-8"><title>iTunes Match 復旧監査</title>
<style>
body{font-family:-apple-system,BlinkMacSystemFont,"Hiragino Sans",sans-serif;margin:32px;color:#202124;background:#f7f8fa}h1,h2{color:#18212f}.safe{padding:14px 18px;background:#e7f6ec;border:1px solid #8bc99e;border-radius:8px}.grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(180px,1fr));gap:12px}.card{background:#fff;border:1px solid #dde2e8;border-radius:8px;padding:14px}.value{font-size:1.8rem;font-weight:700}table{border-collapse:collapse;width:100%;background:#fff;font-size:13px}th,td{border:1px solid #dde2e8;padding:7px;vertical-align:top;text-align:left}th{background:#eef1f5;position:sticky;top:0}.scroll{overflow:auto;max-height:70vh}.mono{font-family:ui-monospace,SFMono-Regular,monospace;word-break:break-all}.warn{color:#9a4b00}.bad{color:#a31313;font-weight:600}</style></head>
<body><h1>iTunes Match / Music 復旧監査</h1>
<p class="safe"><strong>読み取り専用監査です。</strong> Musicライブラリ、外付け音源、バックアップへの書き込みは行っていません。</p>
<div class="grid">
<div class="card"><div>Music曲数</div><div class="value">{{.Summary.MusicTracks}}</div></div>
<div class="card"><div>外付け音源</div><div class="value">{{.Summary.MediaFiles}}</div></div>
<div class="card"><div>バックアップ音源</div><div class="value">{{.Summary.BackupFiles}}</div></div>
<div class="card"><div>バックアップ相対パス欠損</div><div class="value">{{.Summary.BackupPathAbsentFromMedia}}</div></div>
<div class="card"><div>要確認曲</div><div class="value">{{.IssueTotal}}</div></div>
<div class="card"><div>Androidプレイリスト欠損参照</div><div class="value">{{.Summary.AndroidPlaylistMissingEntries}}</div></div>
</div>
<h2>推奨処理</h2><div class="grid">{{range .RecommendationCounts}}<div class="card"><div>{{.Name}}</div><div class="value">{{.Count}}</div></div>{{end}}</div>
<h2>曲状態</h2><div class="grid">{{range .StateCounts}}<div class="card"><div>{{.Name}}</div><div class="value">{{.Count}}</div></div>{{end}}</div>
<h2>クラウド状況</h2><div class="grid">{{range .CloudCounts}}<div class="card"><div>{{.Name}}</div><div class="value">{{.Count}}</div></div>{{end}}</div>
<h2>要確認曲（最大1000件）</h2><p>完全一覧は issues.csv と audit.json にあります。</p>
<div class="scroll"><table><thead><tr><th>推奨</th><th>状態</th><th>曲</th><th>クラウド</th><th>外付け候補</th><th>バックアップ候補</th><th>プレイリスト</th></tr></thead><tbody>
{{range .Issues}}<tr><td class="bad">{{.Recommendation}}</td><td>{{.State}}<br>{{.Reason}}</td><td><strong>{{.Track.Name}}</strong><br>{{.Track.Artist}}<br>{{.Track.Album}}<br><span class="mono">{{.Track.PersistentID}}</span></td><td>{{.Track.CloudStatus}}</td><td class="mono">{{match .MediaMatch}}</td><td class="mono">{{match .BackupMatch}}</td><td>{{joinPlaylists .PlaylistMembership}}</td></tr>{{end}}
</tbody></table></div>
<h2>入力スナップショットSHA-256</h2>{{range $name,$hash := .InputHashes}}<p><span class="mono">{{$name}}: {{$hash}}</span></p>{{end}}
<p>生成日時: {{.GeneratedAt}}</p></body></html>`
