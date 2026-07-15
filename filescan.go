package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/dhowden/tag"
	"github.com/hcl/audioduration"
)

var audioExtensions = map[string]struct{}{
	".aac":  {},
	".aif":  {},
	".aiff": {},
	".alac": {},
	".flac": {},
	".m4a":  {},
	".m4v":  {},
	".mp3":  {},
	".mp4":  {},
	".wav":  {},
}

func ScanAudioFiles(ctx context.Context, root, source string, workers int, skipMetadata bool) ([]AudioFile, error) {
	var paths []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return fmt.Errorf("%s を走査できません: %w", path, walkErr)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 || !isAudioPath(path) {
			return nil
		}
		paths = append(paths, path)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(paths)

	type item struct {
		file AudioFile
		err  error
	}
	jobs := make(chan string)
	results := make(chan item, workers)
	var wg sync.WaitGroup
	var completed atomic.Int64

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for path := range jobs {
				file, inspectErr := inspectAudioFile(root, source, path, skipMetadata)
				results <- item{file: file, err: inspectErr}
				n := completed.Add(1)
				if n%1000 == 0 || n == int64(len(paths)) {
					fmt.Printf("  %s: %d / %d\n", source, n, len(paths))
				}
			}
		}()
	}

	go func() {
		defer close(jobs)
		for _, path := range paths {
			select {
			case <-ctx.Done():
				return
			case jobs <- path:
			}
		}
	}()
	go func() {
		wg.Wait()
		close(results)
	}()

	files := make([]AudioFile, 0, len(paths))
	var scanErrors []error
	for result := range results {
		files = append(files, result.file)
		if result.err != nil {
			scanErrors = append(scanErrors, result.err)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].RelativePath < files[j].RelativePath })
	if len(scanErrors) != 0 {
		return files, fmt.Errorf("%d件のファイル情報を取得できませんでした（最初のエラー: %w）", len(scanErrors), scanErrors[0])
	}
	return files, nil
}

func inspectAudioFile(root, source, path string, skipMetadata bool) (result AudioFile, returnedErr error) {
	result.Source = source
	result.Path = path
	result.Extension = strings.ToLower(filepath.Ext(path))
	relative, err := filepath.Rel(root, path)
	if err != nil {
		return result, err
	}
	result.RelativePath = relative
	info, err := os.Stat(path)
	if err != nil {
		return result, err
	}
	result.Size = info.Size()
	result.ModifiedAt = info.ModTime()
	if skipMetadata {
		return result, nil
	}

	defer func() {
		if recovered := recover(); recovered != nil {
			returnedErr = fmt.Errorf("%s の解析中に例外: %v", path, recovered)
			result.MetadataError = returnedErr.Error()
		}
	}()

	var metadataErr error
	file, err := os.Open(path)
	if err != nil {
		return result, err
	}
	metadata, err := tag.ReadFrom(file)
	closeErr := file.Close()
	if err != nil {
		metadataErr = fmt.Errorf("タグ: %w", err)
	} else {
		result.Title = metadata.Title()
		result.Artist = metadata.Artist()
		result.AlbumArtist = metadata.AlbumArtist()
		result.Album = metadata.Album()
		result.Genre = metadata.Genre()
		result.Year = metadata.Year()
		result.TrackNumber, result.TrackCount = metadata.Track()
		result.DiscNumber, result.DiscCount = metadata.Disc()
	}
	if closeErr != nil && metadataErr == nil {
		metadataErr = closeErr
	}

	duration, durationErr := audioDuration(path)
	if durationErr == nil && duration > 0 {
		result.DurationMS = int64(math.Round(duration * 1000))
	}
	combined := combineErrors(metadataErr, durationErr)
	if combined != nil {
		result.MetadataError = combined.Error()
	}
	return result, nil
}

func audioDuration(path string) (float64, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer file.Close()

	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp3":
		return audioduration.Mp3(file)
	case ".m4a", ".m4v", ".mp4", ".alac", ".raw":
		return audioduration.Mp4(file)
	case ".flac":
		return audioduration.FLAC(file)
	default:
		return 0, fmt.Errorf("再生時間取得未対応形式: %s", filepath.Ext(path))
	}
}

func combineErrors(errs ...error) error {
	var messages []string
	for _, err := range errs {
		if err != nil {
			messages = append(messages, err.Error())
		}
	}
	if len(messages) == 0 {
		return nil
	}
	return errors.New(strings.Join(messages, "; "))
}

func isAudioPath(path string) bool {
	_, ok := audioExtensions[strings.ToLower(filepath.Ext(path))]
	return ok
}
