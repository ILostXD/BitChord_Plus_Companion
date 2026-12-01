package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// When the library has another edition of something asked for (the standard album when the
// deluxe is requested, say) the user is asked once: keep theirs, or download this one. The
// answer is kept here for good, so the same album never asks again however it is requested.

type editionChoice struct {
	Kind    string    // "album" or "track"
	Title   string    // base title, see baseTitle
	Deluxe  bool      // the request was for an extended edition
	Artists []string  // normalised credits
	Keep    bool      // true: keep what the library has; false: download the requested edition
	At      time.Time `json:",omitempty"`
}

var choicesMu sync.Mutex

func (a *acquisitionService) choicesPath() string {
	return filepath.Join(a.cfg.downloadPath, "glaze", "edition-choices.json")
}

func (a *acquisitionService) loadChoices() []editionChoice {
	var out []editionChoice
	if raw, err := os.ReadFile(a.choicesPath()); err == nil {
		_ = json.Unmarshal(raw, &out)
	}
	return out
}

// choiceFor: the remembered answer for [title] by [artist], if there is one.
func choiceFor(choices []editionChoice, artist, title, kind string) (editionChoice, bool) {
	base, deluxe, names := baseTitle(title), isDeluxe(title), credits(artist)
	for _, c := range choices {
		if c.Kind == kind && c.Title == base && c.Deluxe == deluxe && overlap(c.Artists, names) {
			return c, true
		}
	}
	return editionChoice{}, false
}

// rememberChoice stores the user's answer for [j], replacing an earlier one for the same thing.
func (a *acquisitionService) rememberChoice(j acquisitionJob, keep bool) error {
	if a.cfg.downloadPath == "" {
		return nil
	}
	choicesMu.Lock()
	defer choicesMu.Unlock()
	choices := a.loadChoices()
	next := editionChoice{Kind: j.Kind, Title: baseTitle(j.Title), Deluxe: isDeluxe(j.Title), Artists: credits(j.Artist), Keep: keep, At: time.Now().UTC()}
	kept := choices[:0]
	for _, c := range choices {
		if !(c.Kind == next.Kind && c.Title == next.Title && c.Deluxe == next.Deluxe && overlap(c.Artists, next.Artists)) {
			kept = append(kept, c)
		}
	}
	raw, _ := json.Marshal(append(kept, next))
	if err := os.MkdirAll(filepath.Dir(a.choicesPath()), 0o755); err != nil {
		return err
	}
	tmp := a.choicesPath() + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, a.choicesPath())
}

// applyChoice: a question the user has already answered gets that answer instead.
func (a *acquisitionService) applyChoice(artist, title, kind string, d libraryDecision) libraryDecision {
	if d.Action != decideReview || a.cfg.downloadPath == "" {
		return d
	}
	choicesMu.Lock()
	c, ok := choiceFor(a.loadChoices(), artist, title, kind)
	choicesMu.Unlock()
	if !ok {
		return d
	}
	if c.Keep {
		return libraryDecision{decideSkip, "You chose to keep the version in your library. " + d.Summary}
	}
	return libraryDecision{Action: decideDownload}
}
