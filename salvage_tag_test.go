package main

import "testing"

func TestSalvageTaggedFilenameIsUniqueAndM4A(t *testing.T) {
	item := SalvageValidationItem{PersistentID: "036CB1D63AE9978A", Name: "a/b:c\\d\n"}
	got := salvageTaggedFilename(item)
	want := "036CB1D63AE9978A - a_b_c_d.m4a"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
