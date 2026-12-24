package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/andreisugu/flintarr/internal/library"
	"github.com/andreisugu/flintarr/internal/lists"
	"github.com/andreisugu/flintarr/internal/scoring"
	"github.com/andreisugu/flintarr/internal/state"
	"github.com/andreisugu/flintarr/internal/watchlist"
)

func (s *Server) handleCatalogDiscover(w http.ResponseWriter, r *http.Request, rawKind, q string) {
	if q == "" {
		writeJSON(w, http.StatusOK, map[string]any{"results": []any{}})
		return
	}
	items, err := s.meta.SearchLibraryMeta(r.Context(), rawKind, q)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	var mt library.MediaType
	switch rawKind {
	case "book", "books":
		mt = library.TypeBook
	case "comic", "comics", "manga":
		mt = library.TypeComic
	case "music":
		mt = library.TypeMusic
	}
	existing := s.stateStore.MediaItemsByType(mt)
	existingNorm := make(map[string]bool, len(existing)*2)
	existingExt := make(map[string]bool, len(existing)*2)
	for _, it := range existing {
		if k := library.NormalizeTitle(it.Title); k != "" {
			existingNorm[k] = true
		}
		for ek, ev := range it.ExternalIDs {
			if ev != "" {
				existingExt[ek+":"+ev] = true
			}
		}
	}
	type catalogDiscoverView struct {
		Type        string            `json:"type"`
		Title       string            `json:"title"`
		Subtitle    string            `json:"subtitle,omitempty"`
		Year        int               `json:"year,omitempty"`
		PosterURL   string            `json:"poster_url,omitempty"`
		Overview    string            `json:"overview,omitempty"`
		Rating      float64           `json:"rating,omitempty"`
		Status      string            `json:"status,omitempty"`
		ExternalIDs map[string]string `json:"external_ids,omitempty"`
		InLibrary   bool              `json:"in_library"`
	}
	out := make([]catalogDiscoverView, 0, len(items))
	for _, it := range items {
		inLib := existingNorm[library.NormalizeTitle(it.Title)]
		if !inLib {
			for ek, ev := range it.ExternalIDs {
				if ev != "" && existingExt[ek+":"+ev] {
					inLib = true
					break
				}
			}
		}
		out = append(out, catalogDiscoverView{
			Type:        it.Type,
			Title:       it.Title,
			Subtitle:    it.Subtitle,
			Year:        it.Year,
			PosterURL:   it.PosterURL,
			Overview:    it.Overview,
			Rating:      it.Rating,
			Status:      it.Status,
			ExternalIDs: it.ExternalIDs,
			InLibrary:   inLib,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": out})
}

func (s *Server) handleScoringPresets(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"presets": scoring.BuiltinPresets(),
	})
}

func (s *Server) handleApplyScoringPreset(w http.ResponseWriter, r *http.Request) {
	presetID := strings.TrimSpace(r.PathValue("id"))
	if presetID == "" {
		writeErr(w, http.StatusBadRequest, "preset id is required")
		return
	}
	if _, ok := scoring.FindPreset(presetID); !ok {
		writeErr(w, http.StatusNotFound, fmt.Sprintf("unknown preset %q", presetID))
		return
	}
	var applied state.QualityProfile
	updated, err := s.stateStore.Mutate(func(d *state.Data) error {
		p, err := scoring.ApplyPreset(d, presetID)
		if err != nil {
			return err
		}
		applied = p
		return nil
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"profile":  applied,
		"profiles": updated.Profiles,
		"scoring":  updated.Scoring,
	})
}

func (s *Server) handleSyncImportLists(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	added, skipped, errs := s.SyncImportLists(r.Context(), strings.TrimSpace(req.ID))
	if errs == nil {
		errs = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           len(errs) == 0,
		"added":        added,
		"skipped":      skipped,
		"errors":       errs,
		"import_lists": s.stateStore.Snapshot().ImportLists,
	})
}

// SyncImportLists fetches enabled configured import lists (or a single list by
// id) and adds unseen movies to state.MediaItems and unseen anime/shows to
// watchlist.Store without duplicating existing items.
func (s *Server) SyncImportLists(ctx context.Context, onlyID string) (added int, skipped int, errs []string) {
	if s.stateStore == nil || s.listsClient == nil {
		return 0, 0, nil
	}
	snap := s.stateStore.Snapshot()
	var targets []lists.ImportListConfig
	for _, cfg := range snap.ImportLists {
		if onlyID != "" {
			if cfg.ID == onlyID {
				targets = append(targets, cfg)
			}
			continue
		}
		if cfg.Enabled {
			targets = append(targets, cfg)
		}
	}
	if len(targets) == 0 {
		return 0, 0, nil
	}

	movieSpec, hasMovieSpec := library.GetSpec(library.TypeMovie)
	syncedIDs := make(map[string]time.Time, len(targets))

	for _, cfg := range targets {
		fctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		entries, err := s.listsClient.Fetch(fctx, cfg)
		cancel()
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", cfg.Name, err))
			continue
		}
		syncedIDs[cfg.ID] = time.Now().UTC()

		for _, entry := range entries {
			title := strings.TrimSpace(entry.Title)
			if title == "" {
				continue
			}
			mt := strings.ToLower(strings.TrimSpace(entry.MediaType))
			if mt == "" {
				mt = strings.ToLower(strings.TrimSpace(cfg.MediaType))
			}
			switch mt {
			case "movie":
				if !hasMovieSpec {
					skipped++
					continue
				}
				existing := s.stateStore.MediaItemsByType(library.TypeMovie)
				if isMovieInLibraryItems(existing, title, entry.ExternalIDs["imdb"], entry.Year) {
					skipped++
					continue
				}
				folder := title
				if movieSpec.FormatFolder != nil {
					folder = movieSpec.FormatFolder(title, entry.Year)
				}
				quality := strings.TrimSpace(cfg.Quality)
				if quality == "" {
					quality = movieSpec.DefaultQuality
				}
				item := library.MediaItem{
					ID:              library.Slug(library.TypeMovie, title, entry.Year),
					Type:            library.TypeMovie,
					Title:           title,
					Year:            entry.Year,
					Folder:          folder,
					Monitored:       cfg.AutoMonitor,
					MinAvailability: "released",
					Quality:         quality,
					ProfileID:       movieSpec.DefaultProfileID,
					ExternalIDs:     entry.ExternalIDs,
					PosterURL:       entry.PosterURL,
					Overview:        entry.Overview,
					Rating:          entry.Rating,
					Notes:           "Imported from list: " + cfg.Name,
				}
				if _, err := s.stateStore.AddMediaItem(item); err != nil {
					skipped++
				} else {
					added++
				}
			case "anime", "shows":
				if s.store == nil {
					skipped++
					continue
				}
				wl, err := s.store.Load()
				if err != nil {
					errs = append(errs, fmt.Sprintf("load watchlist: %v", err))
					continue
				}
				norm := library.NormalizeTitle(title)
				dup := false
				for _, sr := range wl.All() {
					if library.NormalizeTitle(sr.Title) == norm || library.NormalizeTitle(sr.Folder) == norm {
						dup = true
						break
					}
				}
				if dup {
					skipped++
					continue
				}
				kind := watchlist.KindAnime
				if mt == "shows" {
					kind = watchlist.KindShows
				}
				quality := strings.TrimSpace(cfg.Quality)
				if quality == "" {
					quality = "1080p"
				}
				folder := watchlist.SanitizeFolderName(title)
				var aniID int
				if raw := strings.TrimSpace(entry.ExternalIDs["anilist"]); raw != "" {
					_, _ = fmt.Sscanf(raw, "%d", &aniID)
				}
				newSr := watchlist.Series{
					ID:        watchlist.Slug(kind, title),
					Kind:      kind,
					Title:     title,
					Folder:    folder,
					Quality:   quality,
					Monitored: cfg.AutoMonitor,
					AniListID: aniID,
					Tags:      []string{"import-list"},
				}
				if _, err := s.store.Mutate(ctx, func(w *watchlist.Watchlist) error {
					if kind == watchlist.KindAnime {
						w.Anime = append(w.Anime, newSr)
					} else {
						w.Shows = append(w.Shows, newSr)
					}
					return nil
				}); err != nil {
					errs = append(errs, fmt.Sprintf("add %s: %v", title, err))
				} else {
					added++
				}
			default:
				skipped++
			}
		}
	}

	if len(syncedIDs) > 0 {
		_, _ = s.stateStore.Mutate(func(d *state.Data) error {
			for i := range d.ImportLists {
				if ts, ok := syncedIDs[d.ImportLists[i].ID]; ok {
					d.ImportLists[i].LastSyncedAt = ts
				}
			}
			return nil
		})
	}
	return added, skipped, errs
}
