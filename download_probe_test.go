package main

import (
	"context"
	"testing"
)

func TestParseDownloadProbeOutputPreservesTrailingEmptyFields(t *testing.T) {
	track := RecoveryPlanTrack{
		PersistentID: "0123456789ABCDEF",
		Name:         "test",
		Action:       "download_probe_uploaded_no_source",
	}
	item, err := parseDownloadProbeOutput(context.Background(), []byte("0123456789ABCDEF\tserver_file_corrupt\tuploaded\t\t\n"), track)
	if err != nil {
		t.Fatal(err)
	}
	if item.Result != "server_file_corrupt" || item.CloudStatus != "uploaded" {
		t.Fatalf("unexpected item: %#v", item)
	}
	if item.ClassName != "" || item.Location != "" {
		t.Fatalf("trailing empty fields were not preserved: %#v", item)
	}
}

func TestParseDownloadProbeOutputRejectsWrongPersistentID(t *testing.T) {
	track := RecoveryPlanTrack{PersistentID: "0123456789ABCDEF"}
	_, err := parseDownloadProbeOutput(context.Background(), []byte("FEDCBA9876543210\ttimeout\tuploaded\t\t\n"), track)
	if err == nil {
		t.Fatal("expected persistent ID mismatch to fail")
	}
}
