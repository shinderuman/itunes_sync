package main

import (
	"crypto/sha256"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

func ValidateAuditPaths(cfg *AuditConfig) error {
	media, err := canonicalExistingDir(cfg.MediaRoot)
	if err != nil {
		return fmt.Errorf("media-root: %w", err)
	}
	backup, err := canonicalExistingDir(cfg.BackupRoot)
	if err != nil {
		return fmt.Errorf("backup-root: %w", err)
	}
	output, err := canonicalFuturePath(cfg.OutputDir)
	if err != nil {
		return fmt.Errorf("output: %w", err)
	}
	if samePath(media, backup) {
		return fmt.Errorf("media-root と backup-root が同じです: %s", media)
	}
	if pathWithin(output, media) || pathWithin(output, backup) {
		return fmt.Errorf("安全のため出力先を音源またはバックアップ配下にはできません: %s", output)
	}
	if samePath(output, media) || samePath(output, backup) {
		return fmt.Errorf("安全のため出力先と入力元を同じ場所にはできません: %s", output)
	}
	cfg.MediaRoot = media
	cfg.BackupRoot = backup
	cfg.OutputDir = output
	return nil
}

func canonicalExistingDir(path string) (string, error) {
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
	if !info.IsDir() {
		return "", fmt.Errorf("ディレクトリではありません: %s", resolved)
	}
	return filepath.Clean(resolved), nil
}

func canonicalFuturePath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	abs = filepath.Clean(abs)
	probe := abs
	var suffix []string
	for {
		resolved, resolveErr := filepath.EvalSymlinks(probe)
		if resolveErr == nil {
			for i := len(suffix) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, suffix[i])
			}
			return filepath.Clean(resolved), nil
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			return "", resolveErr
		}
		suffix = append(suffix, filepath.Base(probe))
		probe = parent
	}
}

func pathWithin(path, root string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func samePath(a, b string) bool {
	return filepath.Clean(a) == filepath.Clean(b)
}

func fileURLPath(raw string) string {
	if raw == "" {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "file" {
		return ""
	}
	// url.Parse has already unescaped Path. Unescaping it a second time breaks
	// valid filenames containing a literal percent sign (for example
	// "10 51%.m4a") and can turn a literal "%20" into a space.
	if parsed.Path == "" {
		return ""
	}
	return filepath.Clean(parsed.Path)
}

func sha256File(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}
