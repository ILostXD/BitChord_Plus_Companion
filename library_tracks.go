package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// An album counts as already in the library only when its songs are: a folder with the same
// name can be a different edition, a few loose tracks, or a mislabelled copy. The album's own
// tracklist (Deezer) is compared with the library album's songs, title by title.

// missingTracks: the titles of [want] that [have] has no song for, compared as base titles
// ("Song (feat. X)" is "Song", "Song (Live)" is not), in [want]'s order.
func missingTracks(want, have []string) []string {
	owned := map[string]bool{}
	for _, t := range have {
		owned[baseTitle(t)] = true
	}
	var missing []string
	for _, t := range want {
		if !owned[baseTitle(t)] {
			missing = append(missing, t)
		}
	}
	return missing
}

// decideByTracks turns a name match into a decision from the tracks: everything there is a
// skip, anything missing (or no way to tell) is a question for the user, never a silent skip.
func decideByTracks(libTitle string, have, want []string, wantErr error) libraryDecision {
	if wantErr != nil || len(want) == 0 {
		return libraryDecision{decideReview, fmt.Sprintf("“%s” is in your library (%d songs), but its tracks couldn't be compared with this album's", libTitle, len(have))}
	}
	missing := missingTracks(want, have)
	if len(missing) == 0 {
		return libraryDecision{decideSkip, fmt.Sprintf("Already in your library as “%s” (all %d songs)", libTitle, len(want))}
	}
	return libraryDecision{decideReview, fmt.Sprintf("You have “%s” with %d of its %d songs. Missing: %s",
		libTitle, len(want)-len(missing), len(want), listSome(missing, 3))}
}

// listSome: up to [n] names, then how many more.
func listSome(names []string, n int) string {
	if len(names) <= n {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(names[:n], ", "), len(names)-n)
}

// sameAlbums: every library album a request names, by base title and a shared credit (the
// standard and the deluxe edition can both be there).
func sameAlbums(artist, title string, library []libAlbum) []libAlbum {
	want, wantArtists := baseTitle(title), credits(artist)
	var out []libAlbum
	for _, al := range library {
		if baseTitle(al.Title) == want && overlap(wantArtists, credits(append([]string{al.Artist}, al.Artists...)...)) {
			out = append(out, al)
		}
	}
	return out
}

// ---- Lookups ---------------------------------------------------------------------------------

// librarySongTitles: the titles of the library album [id].
func (a *acquisitionService) librarySongTitles(ctx context.Context, id string) ([]string, error) {
	album, err := a.ndAlbum(ctx, id)
	if err != nil {
		return nil, err
	}
	titles := make([]string, 0, len(album.Song))
	for _, s := range album.Song {
		titles = append(titles, s.Title)
	}
	return titles, nil
}

// catalogueTracks: the tracklist of the album [title] by [artist], in the same edition
// (deluxe or not) as asked for.
func (a *acquisitionService) catalogueTracks(ctx context.Context, artist, title string) ([]string, error) {
	var found struct {
		Data []struct {
			ID     json.Number `json:"id"`
			Title  string      `json:"title"`
			Artist struct{ Name string }
		} `json:"data"`
	}
	q := cleanArtist(artist) + " " + stripLabels(title)
	if _, err := a.request(ctx, http.MethodGet, "https://api.deezer.com/search/album?limit=25&q="+url.QueryEscape(q), nil, nil, &found); err != nil {
		return nil, err
	}
	for _, al := range found.Data {
		if baseTitle(al.Title) != baseTitle(title) || !overlap(credits(artist), credits(al.Artist.Name)) || isDeluxe(al.Title) != isDeluxe(title) {
			continue
		}
		album, err := a.catalogueAlbum(ctx, al.ID.String())
		if err != nil {
			return nil, err
		}
		titles := make([]string, 0, len(album.Tracks.Data))
		for _, raw := range album.Tracks.Data {
			var t struct{ Title string }
			if json.Unmarshal(raw, &t) == nil && t.Title != "" {
				titles = append(titles, t.Title)
			}
		}
		return titles, nil
	}
	return nil, errors.New("album_not_in_catalogue")
}

// confirmAlbum checks a name match against the tracks. [d] is decideAlbum's answer; only a
// skip or a deluxe question (both from a name match) are looked at again. [artist] may carry
// the artist's other names for matching; [asked] is the credit as requested, for the search.
func (a *acquisitionService) confirmAlbum(ctx context.Context, artist, asked, title string, d libraryDecision, albums []libAlbum) libraryDecision {
	matches := sameAlbums(artist, title, albums)
	if len(matches) == 0 {
		return d
	}
	want, wantErr := a.catalogueTracks(ctx, asked, title)
	// Of the editions the library has, the one closest to what is asked for decides.
	var best libraryDecision
	bestMissing := -1
	for _, match := range matches {
		have, err := a.librarySongTitles(ctx, match.ID)
		if err != nil {
			continue
		}
		missing := len(missingTracks(want, have))
		if bestMissing < 0 || missing < bestMissing {
			best, bestMissing = decideByTracks(match.Title, have, want, wantErr), missing
		}
	}
	if bestMissing < 0 {
		// The library answered the search a moment ago; without its tracks, ask rather than guess.
		return libraryDecision{decideReview, fmt.Sprintf("“%s” is in your library, but its songs couldn't be read to compare", matches[0].Title)}
	}
	return best
}
