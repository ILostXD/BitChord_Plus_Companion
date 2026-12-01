package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEditionChoiceIsRememberedForGood(t *testing.T) {
	a := &acquisitionService{cfg: config{downloadPath: t.TempDir()}, jobs: map[string]*acquisitionJob{}}
	ask := libraryDecision{decideReview, "You have “Nothing Was The Same” (13 songs)"}

	if d := a.applyChoice("Drake", "Nothing Was The Same (Deluxe)", "album", ask); d.Action != decideReview {
		t.Fatalf("asked before any answer: %+v", d)
	}
	// "Keep mine" on the dashboard.
	job := &acquisitionJob{ID: "j1", Artist: "Drake", Title: "Nothing Was The Same (Deluxe)", Kind: "album", Status: "needs_review", Error: "library_review"}
	a.jobs[job.ID] = job
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`{"action":"skip"}`))
	req.SetPathValue("jobId", job.ID)
	a.decide(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("decide: %d %s", rec.Code, rec.Body)
	}

	// The same album, however it is credited or labelled, keeps the answer.
	for _, artist := range []string{"Drake", "Drake, Rihanna"} {
		if d := a.applyChoice(artist, "Nothing Was the Same (Deluxe Edition)", "album", ask); d.Action != decideSkip {
			t.Fatalf("%s asked again: %+v", artist, d)
		}
	}
	// The standard edition, a song, or another artist's album of that name are other questions.
	if d := a.applyChoice("Drake", "Nothing Was The Same", "album", ask); d.Action != decideReview {
		t.Fatalf("standard edition took the deluxe answer: %+v", d)
	}
	if d := a.applyChoice("Someone Else", "Nothing Was The Same (Deluxe)", "album", ask); d.Action != decideReview {
		t.Fatalf("another artist took the answer: %+v", d)
	}

	// Changing one's mind replaces the answer.
	if err := a.rememberChoice(*job, false); err != nil {
		t.Fatal(err)
	}
	if d := a.applyChoice("Drake", "Nothing Was The Same (Deluxe)", "album", ask); d.Action != decideDownload {
		t.Fatalf("new answer not used: %+v", d)
	}
	if n := len(a.loadChoices()); n != 1 {
		t.Fatalf("%d answers stored", n)
	}
	// Only questions are answered: a plain skip or download is left alone.
	if d := a.applyChoice("Drake", "Nothing Was The Same (Deluxe)", "album", libraryDecision{Action: decideSkip}); d.Action != decideSkip {
		t.Fatalf("%+v", d)
	}
}
