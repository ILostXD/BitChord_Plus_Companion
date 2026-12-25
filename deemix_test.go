package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestDeemixProviderOrder(t *testing.T) {
	t.Setenv("NAVIDROME_API_URL", "http://navidrome.test")
	t.Setenv("SLSKD_API_URL", "http://slskd.test")
	t.Setenv("DOWNLOADS_ENABLED", "false")
	t.Setenv("ACQUISITION_PROVIDER_ORDER", "qobuz,slskd")
	t.Setenv("DEEMIX_LOGIN_FILE", "")
	cfg, err := loadConfig()
	if err != nil || !slices.Equal(cfg.providerOrder, []string{"qobuz", "slskd", "deemix"}) {
		t.Fatalf("legacy config: %v, %v", cfg.providerOrder, err)
	}
	svc := acquisitionService{cfg: config{
		providerOrder: []string{"deemix", "qobuz", "slskd"}, slskdURL: "http://slskd.test",
		qobuzUsername: "user", qobuzPassword: "password",
	}}
	if got := svc.providers(); !slices.Equal(got, []string{"qobuz", "slskd"}) {
		t.Fatalf("unconfigured provider included: %v", got)
	}
	svc.cfg.deemixLoginFile = "/run/deemix/login.json"
	if got := svc.providers(); !slices.Equal(got, []string{"deemix", "qobuz", "slskd"}) {
		t.Fatalf("provider order: %v", got)
	}
}

func TestDeemixTrackMatching(t *testing.T) {
	var tracks []deemixTrack
	err := json.Unmarshal([]byte(`[
		{"id":1,"title":"Track","artist":{"name":"Other Artist"},"album":{"title":"Album"}},
		{"id":2,"title":"Track","artist":{"name":"Artist"},"album":{"title":"Album (Deluxe)"}},
		{"id":3,"title":"Track (Live)","artist":{"name":"Artist"},"album":{"title":"Album"}},
		{"id":4,"title":"Track","artist":{"name":"Artist"},"album":{"title":"Album"}}
	]`), &tracks)
	if err != nil {
		t.Fatal(err)
	}
	job := &acquisitionJob{Title: "Track", Artist: "Artist", AlbumTitle: "Album"}
	if got := bestDeemixTrack(tracks, job); got != "4" {
		t.Fatalf("picked %q", got)
	}
	if got := bestDeemixTrack(tracks[:3], job); got != "" {
		t.Fatalf("accepted incorrect edition: %q", got)
	}
}

func TestDeemixStagingInventoryAndFallback(t *testing.T) {
	root := t.TempDir()
	id := "0123456789abcdef0123456789abcdef"
	jobDir := filepath.Join(root, "glaze", id)
	source := filepath.Join(jobDir, "deemix")
	if err := os.MkdirAll(source, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"1 - 01 - Track.flac", "1 - 02 - Another.flac"} {
		if err := os.WriteFile(filepath.Join(source, name), []byte("test"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if files, err := deemixFiles(source, 2, "flac"); err != nil || len(files) != 2 {
		t.Fatalf("complete inventory: %v, %v", files, err)
	}
	if _, err := deemixFiles(source, 3, "flac"); err == nil {
		t.Fatal("accepted an incomplete album")
	}
	if _, err := deemixFiles(source, 2, "320"); err == nil {
		t.Fatal("accepted mismatching bitrate format")
	}
	other := filepath.Join(jobDir, "other-provider.flac")
	if err := os.WriteFile(other, []byte("unrelated"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := clearDeemixStaging(root, id); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatal("fallback deleted another provider's file", err)
	}
}
