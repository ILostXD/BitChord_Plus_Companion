package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type deemixTrack struct {
	ID     json.Number `json:"id"`
	Title  string      `json:"title"`
	Artist struct {
		Name string `json:"name"`
	} `json:"artist"`
	Album struct {
		Title string `json:"title"`
	} `json:"album"`
}

func exactDeemixTitle(candidate, wanted string) bool {
	if normalize(wanted) == "" {
		return strings.TrimSpace(candidate) == strings.TrimSpace(wanted)
	}
	return normalize(candidate) == normalize(wanted) && sameReleaseVariant(candidate, wanted)
}

func bestDeemixTrack(tracks []deemixTrack, j *acquisitionJob) string {
	for _, track := range tracks {
		if !validCatalogueID(track.ID.String()) || !exactDeemixTitle(track.Title, j.Title) ||
			!overlap(credits(track.Artist.Name), credits(j.Artist)) {
			continue
		}
		if j.AlbumTitle != "" && !exactDeemixTitle(track.Album.Title, j.AlbumTitle) {
			continue
		}
		if compilationSource(track.Album.Title) && !compilationSource(j.AlbumTitle) {
			continue
		}
		return track.ID.String()
	}
	return ""
}

func (a *acquisitionService) deemixReleaseID(ctx context.Context, j *acquisitionJob) (string, error) {
	if j.Kind == "album" {
		if _, err := a.jobTrackCount(ctx, j); err != nil {
			return "", err
		}
		if validCatalogueID(j.CatalogueAlbumID) {
			return j.CatalogueAlbumID, nil
		}
	} else {
		var results struct {
			Data []deemixTrack `json:"data"`
		}
		query := url.QueryEscape(cleanArtist(j.Artist) + " " + j.Title)
		_, err := a.request(ctx, http.MethodGet, "https://api.deezer.com/search/track?limit=100&q="+query, nil, nil, &results)
		if err != nil {
			return "", errors.New("catalogue_unavailable")
		}
		if id := bestDeemixTrack(results.Data, j); id != "" {
			return id, nil
		}
	}
	return "", errors.New("deemix_no_matching_release")
}

// Set up an isolated CLI profile. The existing deemix service can continue to
// use its own queue and settings independently of Companion's acquisition jobs.
func (a *acquisitionService) runDeemix(ctx context.Context, j *acquisitionJob, source string) error {
	login, err := os.ReadFile(a.cfg.deemixLoginFile)
	var credentials struct {
		ARL string `json:"arl"`
	}
	if err != nil || len(login) > 16<<10 || json.Unmarshal(login, &credentials) != nil || strings.TrimSpace(credentials.ARL) == "" {
		return errors.New("deemix_login_unavailable")
	}
	profile, err := os.MkdirTemp("", "companion-deemix-")
	if err != nil {
		return errors.New("deemix_profile_failed")
	}
	defer os.RemoveAll(profile)
	configDir := filepath.Join(profile, "config")
	if err := os.Mkdir(configDir, 0700); err != nil {
		return errors.New("deemix_profile_failed")
	}
	if err := os.WriteFile(filepath.Join(configDir, "login.json"), login, 0600); err != nil {
		return errors.New("deemix_profile_failed")
	}
	settings, _ := json.Marshal(map[string]any{
		"createAlbumFolder": false, "createArtistFolder": false, "createCDFolder": false,
		"createSingleFolder": false, "albumTracknameTemplate": "%discnumber% - %tracknumber% - %title%",
		"saveArtwork": false, "saveArtworkArtist": false, "syncedLyrics": false,
		"logErrors": false, "logSearched": false, "queueConcurrency": 3,
		"fallbackBitrate": false, "fallbackSearch": false, "fallbackISRC": false,
		"tags": map[string]bool{"trackTotal": true, "discTotal": true},
	})
	if err := os.WriteFile(filepath.Join(configDir, "config.json"), settings, 0600); err != nil {
		return errors.New("deemix_profile_failed")
	}
	bitrate := a.cfg.deemixBitrate
	if bitrate == "" {
		bitrate = "flac"
	}
	command := exec.CommandContext(ctx, "deemix", "--portable", "--path", source, "--bitrate", bitrate, "https://www.deezer.com/"+j.Kind+"/"+j.BatchID)
	command.Dir = profile
	configureQobuzCancellation(command)
	// The CLI can emit account information in its diagnostics; keep it private.
	if err := command.Run(); err != nil {
		return errors.New("deemix_command_failed")
	}
	return nil
}

func deemixFiles(source string, expected int, bitrate string) ([]slskFile, error) {
	entries, err := os.ReadDir(source)
	if err != nil || len(entries) != expected {
		return nil, errors.New("deemix_download_incomplete")
	}
	extension := ".flac"
	if bitrate == "320" || bitrate == "128" {
		extension = ".mp3"
	}
	files := make([]slskFile, 0, expected)
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || !entry.Type().IsRegular() || !info.Mode().IsRegular() || info.Size() == 0 || !strings.EqualFold(filepath.Ext(entry.Name()), extension) {
			return nil, errors.New("deemix_download_file_invalid")
		}
		files = append(files, slskFile{Filename: entry.Name(), Size: info.Size()})
	}
	return files, nil
}

func clearDeemixStaging(downloadPath, id string) error {
	if !validJobID(id) {
		return errors.New("deemix_invalid_job")
	}
	jobDir := filepath.Join(downloadPath, "glaze", id)
	source := filepath.Join(jobDir, "deemix")
	for _, dir := range []string{jobDir, source} {
		info, err := os.Lstat(dir)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("download_directory_missing_or_unsafe")
		}
	}
	entries, err := os.ReadDir(source)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			return errors.New("deemix_download_file_invalid")
		}
	}
	for _, entry := range entries {
		if err := os.Remove(filepath.Join(source, entry.Name())); err != nil {
			return err
		}
	}
	return os.Remove(source)
}

func (a *acquisitionService) processDeemix(ctx context.Context, j *acquisitionJob) error {
	if a.cfg.deemixLoginFile == "" {
		return errors.New("deemix_not_configured")
	}
	if j.Status == "searching" {
		id, err := a.deemixReleaseID(ctx, j)
		if err != nil {
			return err
		}
		j.BatchID, j.Status = id, "downloading"
		if err := a.update(j); err != nil {
			return err
		}
	}
	if !validJobID(j.ID) || !validCatalogueID(j.BatchID) {
		return errors.New("deemix_invalid_job")
	}
	expected := 1
	if j.Kind == "album" {
		var err error
		expected, err = a.jobTrackCount(ctx, j)
		if err != nil {
			return err
		}
	}
	jobDir := filepath.Join(a.cfg.downloadPath, "glaze", j.ID)
	source := filepath.Join(jobDir, "deemix")
	if len(j.Files) == 0 {
		// A previous attempt may have stopped mid-file. Start fresh unless the
		// completed file inventory was already committed to the job journal.
		if err := clearDeemixStaging(a.cfg.downloadPath, j.ID); err != nil {
			return err
		}
	}
	for _, dir := range []string{filepath.Dir(jobDir), jobDir, source} {
		if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("download_directory_missing_or_unsafe")
		}
	}
	if len(j.Files) == 0 {
		if err := a.runDeemix(ctx, j, source); err != nil {
			return err
		}
		files, err := deemixFiles(source, expected, a.cfg.deemixBitrate)
		if err != nil {
			return err
		}
		j.Files = files
		if err := a.update(j); err != nil {
			return err
		}
	}
	if err := a.moveFrom(ctx, j, source); err != nil {
		return err
	}
	j.Status = "moved"
	if err := a.update(j); err != nil {
		return err
	}
	return a.process(ctx, j)
}
