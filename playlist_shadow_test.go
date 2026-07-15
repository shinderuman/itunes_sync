package main

import "testing"

func TestReplacePersistentIDPreservesOrderAndDuplicates(t *testing.T) {
	got := replacePersistentID([]string{"A", "OLD", "B", "OLD", "C"}, "OLD", "NEW")
	want := []string{"A", "NEW", "B", "NEW", "C"}
	if !equalStringSlices(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestContainsPersistentID(t *testing.T) {
	if !containsPersistentID([]string{"A", "B"}, "B") {
		t.Fatal("expected B")
	}
	if containsPersistentID([]string{"A", "B"}, "C") {
		t.Fatal("unexpected C")
	}
}
