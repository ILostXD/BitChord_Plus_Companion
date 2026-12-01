package main

import (
	"errors"
	"strings"
	"testing"
)

func TestMissingTracksComparesBaseTitles(t *testing.T) {
	want := []string{"Intro", "Song (feat. X)", "Other Song", "Song (Live)"}
	have := []string{"intro", "Song", "Other Song"}
	got := missingTracks(want, have)
	if len(got) != 1 || got[0] != "Song (Live)" {
		t.Fatalf("missing = %v", got)
	}
}

func TestDecideByTracks(t *testing.T) {
	cases := []struct {
		name       string
		have, want []string
		err        error
		action     string
		mentions   string
	}{
		{"all there", []string{"A", "B"}, []string{"A", "B (feat. C)"}, nil, decideSkip, "all 2 songs"},
		{"some missing", []string{"A"}, []string{"A", "B", "C"}, nil, decideReview, "1 of its 3 songs. Missing: B, C"},
		{"same name, other songs", []string{"X", "Y"}, []string{"A", "B"}, nil, decideReview, "0 of its 2"},
		{"no tracklist", []string{"A"}, nil, errors.New("down"), decideReview, "couldn't be compared"},
		{"empty tracklist", []string{"A"}, []string{}, nil, decideReview, "couldn't be compared"},
	}
	for _, c := range cases {
		d := decideByTracks("Album", c.have, c.want, c.err)
		if d.Action != c.action || !strings.Contains(d.Summary, c.mentions) {
			t.Errorf("%s: %+v", c.name, d)
		}
	}
}

func TestListSome(t *testing.T) {
	if got := listSome([]string{"a", "b", "c", "d", "e"}, 3); got != "a, b, c and 2 more" {
		t.Fatal(got)
	}
}
