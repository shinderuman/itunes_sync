package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSalvageValidationCandidatesIncludesUnmanifestedRawCapture(t *testing.T) {
	root := t.TempDir()
	filesDir := filepath.Join(root, "files")
	rawPath := filepath.Join(root, "captures", "EA557621B1D6C491", "attempt", "003-download.m4a.raw")
	if err := os.MkdirAll(filepath.Dir(rawPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rawPath, []byte("candidate"), 0o644); err != nil {
		t.Fatal(err)
	}

	got := salvageValidationCandidates(
		RecoveryPlanTrack{PersistentID: "EA557621B1D6C491", Name: "ちょっとした事"},
		salvageManifestTrack{Status: "error"},
		nil,
		filesDir,
	)
	if len(got) != 1 || got[0].Path != rawPath {
		t.Fatalf("unexpected candidates: %#v", got)
	}
}
