package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/andreisugu/flintarr/internal/library"
	"github.com/andreisugu/flintarr/internal/metadata"
	"github.com/andreisugu/flintarr/internal/naming"
	"github.com/andreisugu/flintarr/internal/scanner"
	"github.com/andreisugu/flintarr/internal/search"
	"github.com/andreisugu/flintarr/internal/state"
	"github.com/andreisugu/flintarr/internal/transmission"
	"github.com/andreisugu/flintarr/internal/watchlist"
)

// LibraryItemView augments a stored MediaItem with live disk, torrent and
// quality information for the Library API.
type LibraryItemView struct {
	library.MediaItem
	Status        string                `json:"status"`
	OnDisk        bool                  `json:"on_disk"`
	CutoffUnmet   bool                  `json:"cutoff_unmet"`
	Files         []library.DiskFile    `json:"files"`
	TotalBytes    int64                 `json:"total_bytes"`
	QualityTitle  string                `json:"quality_title,omitempty"`
	DownloadDir   string                `json:"download_dir,omitempty"`
	ActiveTorrent *transmission.Torrent `json:"active_torrent,omitempty"`
	// Flat compatibility fields mirror external_ids for legacy clients.
	IMDbID    string `json:"imdb_id,omitempty"`
	AniListID int    `json:"anilist_id,omitempty"`
}

type untrackedDiskItem struct {
	Title        string             `json:"title"`
	Year         int                `json:"year,omitempty"`
	Folder       string             `json:"folder"`
	Files        []library.DiskFile `json:"files,omitempty"`
	TotalBytes   int64              `json:"total_bytes,omitempty"`
	QualityTitle string             `json:"quality_title,omitempty"`
}

func (s *Server) librarySpec(r *http.Request) (library.TypeSpec, bool) {
	spec, ok := library.GetSpec(library.MediaType(r.PathValue("type")))
	return spec, ok
}

func (s *Server) writeLibrarySpecNotFound(w http.ResponseWriter) {
	writeErr(w, http.StatusNotFound, "unknown library type")
}

// libraryDownloadDir returns the router-side download directory for an item.
func (s *Server) libraryDownloadDir(spec library.TypeSpec, item library.MediaItem) string {
	folder := strings.TrimSpace(item.Folder)
	if folder == "" && spec.FormatFolder != nil {
		folder = spec.FormatFolder(item.Title, item.Year)
	}
	if folder == "" {
		return ""
	}
	if root := strings.TrimRight(strings.TrimSpace(item.RootPath), "/"); root != "" {
		return root + "/" + spec.SubDir + "/" + folder
	}
	if s.store != nil {
		if spec.Type == library.TypeMovie {
			if dir, err := s.store.MovieDownloadDir(folder); err == nil {
				return dir
			}
		}
		root := strings.TrimRight(s.store.RouterMediaRoot(), "/")
		if root != "" {
			return root + "/" + spec.SubDir + "/" + folder
		}
	}
	return ""
}

// diskFilesFromScan resolves files for an item from an already-built scan map.
func diskFilesFromScan(scan map[string][]library.DiskFile, spec library.TypeSpec, item library.MediaItem) []library.DiskFile {
	var keys []string
	if item.Folder != "" {
		keys = append(keys, library.NormalizeTitle(item.Folder))
	}
	if item.Title != "" {
		keys = append(keys, library.NormalizeTitle(item.Title))
	}
	if item.Title != "" && item.Year > 0 {
		keys = append(keys, library.NormalizeTitle(fmt.Sprintf("%s %d", item.Title, item.Year)))
	}
	if spec.FormatFolder != nil {
		keys = append(keys, library.NormalizeTitle(spec.FormatFolder(item.Title, item.Year)))
	}
	for _, key := range keys {
		if key == "" {
			continue
		}
		if files, ok := scan[key]; ok && len(files) > 0 {
			return files
		}
	}
	return nil
}

func trackedKeysForItems(items []library.MediaItem) map[string]bool {
	tracked := make(map[string]bool, len(items)*2)
	for _, item := range items {
		if item.Folder != "" {
			if k := library.NormalizeTitle(item.Folder); k != "" {
				tracked[k] = true
			}
		}
		if item.Title != "" {
			if k := library.NormalizeTitle(item.Title); k != "" {
				tracked[k] = true
			}
		}
		if item.Title != "" && item.Year > 0 {
			if k := library.NormalizeTitle(fmt.Sprintf("%s (%d)", item.Title, item.Year)); k != "" {
				tracked[k] = true
			}
			if k := library.NormalizeTitle(fmt.Sprintf("%s %d", item.Title, item.Year)); k != "" {
				tracked[k] = true
			}
		}
	}
	return tracked
}

func folderNameForFiles(files []library.DiskFile) string {
	if len(files) == 0 {
		return ""
	}
	rel := filepath.ToSlash(strings.TrimPrefix(files[0].RelPath, "/"))
	if i := strings.Index(rel, "/"); i >= 0 {
		return rel[:i]
	}
	name := path.Base(rel)
	return strings.TrimSuffix(name, path.Ext(name))
}

func bestDiskFile(files []library.DiskFile) library.DiskFile {
	var best library.DiskFile
	bestRank := -1
	for _, f := range files {
		r := library.QualityRank(f.Quality)
		if r > bestRank || (r == bestRank && f.Size > best.Size) {
			best = f
			bestRank = r
		}
	}
	return best
}

func untrackedFromScan(scan map[string][]library.DiskFile, tracked map[string]bool) []untrackedDiskItem {
	keys := make([]string, 0, len(scan))
	for k := range scan {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]untrackedDiskItem, 0)
	for _, k := range keys {
		if k == "" || tracked[k] {
			continue
		}
		files := scan[k]
		if len(files) == 0 {
			continue
		}
		folder := folderNameForFiles(files)
		title, year := library.ParseFolderTitleYear(folder)
		if title == "" {
			title = folder
		}
		var total int64
		for _, f := range files {
			total += f.Size
		}
		qt := bestDiskFile(files).QualityTitle
		out = append(out, untrackedDiskItem{
			Title:        title,
			Year:         year,
			Folder:       folder,
			Files:        files,
			TotalBytes:   total,
			QualityTitle: qt,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Folder) < strings.ToLower(out[j].Folder)
	})
	return out
}

func matchLibraryTorrent(torrents []transmission.Torrent, spec library.TypeSpec, item library.MediaItem) *transmission.Torrent {
	if len(torrents) == 0 {
		return nil
	}
	folder := strings.TrimSpace(item.Folder)
	if folder == "" && spec.FormatFolder != nil {
		folder = spec.FormatFolder(item.Title, item.Year)
	}
	lowFolder := strings.ToLower(folder)
	lowTitle := strings.ToLower(strings.TrimSpace(item.Title))
	titleKey := library.NormalizeTitle(item.Title)
	year := strconv.Itoa(item.Year)
	for i := range torrents {
		t := &torrents[i]
		if t.Status == 0 {
			continue
		}
		dir := strings.ToLower(filepath.ToSlash(t.DownloadDir))
		name := strings.ToLower(t.Name)
		nameKey := library.NormalizeTitle(t.Name)
		if lowFolder != "" && strings.Contains(dir, "/"+lowFolder) {
			return t
		}
		if lowTitle != "" && strings.Contains(name, lowTitle) && (item.Year == 0 || strings.Contains(name, year) || strings.Contains(dir, year)) {
			return t
		}
		if titleKey != "" && nameKey != "" && strings.Contains(nameKey, titleKey) && (item.Year == 0 || strings.Contains(nameKey, year)) {
			return t
		}
	}
	return nil
}

func externalID(item library.MediaItem, key string) string {
	if item.ExternalIDs == nil {
		return ""
	}
	return strings.TrimSpace(item.ExternalIDs[key])
}

func flatExternalIDs(item library.MediaItem) (imdb string, anilist int) {
	imdb = externalID(item, "imdb")
	if raw := externalID(item, "anilist"); raw != "" {
		anilist, _ = strconv.Atoi(raw)
	}
	return imdb, anilist
}

// buildLibraryItemView merges stored metadata with scanned files and torrents.
func (s *Server) buildLibraryItemView(spec library.TypeSpec, item library.MediaItem, files []library.DiskFile, torrents []transmission.Torrent) LibraryItemView {
	if files == nil {
		files = []library.DiskFile{}
	}
	var total int64
	for _, f := range files {
		total += f.Size
	}
	targetQ := s.libraryTargetQuality(spec, item)
	best := bestDiskFile(files)
	qualityTitle := item.Quality
	if best.QualityTitle != "" {
		qualityTitle = best.QualityTitle
	} else if best.Quality != "" {
		qualityTitle = best.Quality
	}
	active := matchLibraryTorrent(torrents, spec, item)
	onDisk := len(files) > 0
	cutoff := spec.SupportsUpgrades && onDisk && library.IsCutoffUnmet(targetQ, files)
	status := "missing"
	switch {
	case onDisk:
		status = "on_disk"
	case active != nil:
		status = "downloading"
	case !library.IsAvailable(item, time.Now().UTC()):
		status = "upcoming"
	}
	imdb, anilist := flatExternalIDs(item)
	return LibraryItemView{
		MediaItem:     item,
		Status:        status,
		OnDisk:        onDisk,
		CutoffUnmet:   cutoff,
		Files:         files,
		TotalBytes:    total,
		QualityTitle:  qualityTitle,
		DownloadDir:   s.libraryDownloadDir(spec, item),
		ActiveTorrent: active,
		IMDbID:        imdb,
		AniListID:     anilist,
	}
}

func (s *Server) libraryTargetQuality(spec library.TypeSpec, item library.MediaItem) string {
	if q := strings.ToLower(strings.TrimSpace(item.Quality)); q != "" {
		return q
	}
	if item.ProfileID != "" {
		if prof := s.stateStore.FindProfile(item.ProfileID); prof != nil {
			if q := strings.ToLower(strings.TrimSpace(prof.TargetQuality)); q != "" {
				return q
			}
		}
	}
	return strings.ToLower(strings.TrimSpace(spec.DefaultQuality))
}

func (s *Server) libraryTypeTorrents(ctx context.Context) []transmission.Torrent {
	if s.tx == nil {
		return nil
	}
	list, err := s.tx.List(ctx)
	if err != nil {
		return nil
	}
	return list
}

func (s *Server) handleLibraryTypes(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"types": library.AllSpecs()})
}

func (s *Server) handleListLibraryItems(w http.ResponseWriter, r *http.Request) {
	spec, ok := s.librarySpec(r)
	if !ok {
		s.writeLibrarySpecNotFound(w)
		return
	}
	items := s.stateStore.MediaItemsByType(spec.Type)
	scan := library.ScanTypeDir(s.mediaMountRoot, spec)
	torrents := s.libraryTypeTorrents(r.Context())

	views := make([]LibraryItemView, 0, len(items))
	for _, item := range items {
		var files []library.DiskFile
		if strings.TrimSpace(item.RootPath) != "" {
			files = library.ScanItemFiles(s.mediaMountRoot, spec, item)
		} else {
			files = diskFilesFromScan(scan, spec, item)
		}
		views = append(views, s.buildLibraryItemView(spec, item, files, torrents))
	}
	untracked := untrackedFromScan(scan, trackedKeysForItems(items))
	writeJSON(w, http.StatusOK, map[string]any{
		"type":           spec,
		"media_mounted":  scanner.IsMounted(s.mediaMountRoot),
		"items":          views,
		"untracked_disk": untracked,
	})
}

type libraryAddRequest struct {
	Title           string                     `json:"title"`
	Year            int                        `json:"year"`
	Folder          string                     `json:"folder"`
	Monitored       *bool                      `json:"monitored"`
	MinAvailability string                     `json:"min_availability"`
	ReleaseDate     string                     `json:"release_date"`
	Quality         string                     `json:"quality"`
	ProfileID       string                     `json:"profile_id"`
	Tags            []string                   `json:"tags"`
	MustContain     []string                   `json:"must_contain"`
	MustNotContain  []string                   `json:"must_not_contain"`
	ExternalIDs     map[string]json.RawMessage `json:"external_ids"`
	RootPath        string                     `json:"root_path"`
	IMDbID          string                     `json:"imdb_id"`
	AniListID       json.RawMessage            `json:"anilist_id"`
	PosterURL       string                     `json:"poster_url"`
	Overview        string                     `json:"overview"`
	Rating          float64                    `json:"rating"`
	Notes           string                     `json:"notes"`
	AutoGrabNow     bool                       `json:"auto_grab_now"`
}

func parseAniListIDRaw(raw json.RawMessage) string {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return ""
	}
	var num int
	if err := json.Unmarshal(raw, &num); err == nil {
		if num == 0 {
			return ""
		}
		return strconv.Itoa(num)
	}
	var str string
	if err := json.Unmarshal(raw, &str); err == nil {
		str = strings.TrimSpace(str)
		if str == "" || str == "0" {
			return ""
		}
		return str
	}
	return ""
}

func scalarIDString(raw json.RawMessage) string {
	if v := parseAniListIDRaw(raw); v != "" {
		return v
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return strings.TrimSpace(s)
	}
	return ""
}

func normalizeExternalIDs(in map[string]json.RawMessage, imdb, anilist string) map[string]string {
	var out map[string]string
	for k, raw := range in {
		k = strings.ToLower(strings.TrimSpace(k))
		v := scalarIDString(raw)
		if k == "" || v == "" {
			continue
		}
		if out == nil {
			out = make(map[string]string)
		}
		out[k] = v
	}
	if imdb = strings.TrimSpace(imdb); imdb != "" {
		if out == nil {
			out = make(map[string]string)
		}
		out["imdb"] = imdb
	}
	if anilist = strings.TrimSpace(anilist); anilist != "" {
		if out == nil {
			out = make(map[string]string)
		}
		out["anilist"] = anilist
	}
	return out
}

func (s *Server) addLibraryItemFromRequest(ctx context.Context, spec library.TypeSpec, req libraryAddRequest) (library.MediaItem, LibraryItemView, *search.Release, string, error) {
	title := strings.TrimSpace(req.Title)
	if title == "" {
		return library.MediaItem{}, LibraryItemView{}, nil, "", fmt.Errorf("title is required")
	}
	monitored := true
	if req.Monitored != nil {
		monitored = *req.Monitored
	}
	quality := strings.ToLower(strings.TrimSpace(req.Quality))
	if quality == "" {
		quality = strings.ToLower(strings.TrimSpace(spec.DefaultQuality))
	}
	if quality == "" {
		quality = "1080p"
	}
	profileID := strings.TrimSpace(req.ProfileID)
	if profileID == "" {
		profileID = strings.TrimSpace(spec.DefaultProfileID)
	}
	minAvail := strings.ToLower(strings.TrimSpace(req.MinAvailability))
	if minAvail == "" {
		minAvail = "released"
	}
	folder := strings.TrimSpace(req.Folder)
	if folder == "" && spec.FormatFolder != nil {
		folder = spec.FormatFolder(title, req.Year)
	}
	if folder == "" {
		folder = library.Slug(spec.Type, title, req.Year)
	}
	rootPath, err := cleanRootPath(req.RootPath)
	if err != nil {
		return library.MediaItem{}, LibraryItemView{}, nil, "", &libraryRequestError{status: http.StatusBadRequest, msg: err.Error()}
	}
	item := library.MediaItem{
		ID:              library.Slug(spec.Type, title, req.Year),
		Type:            spec.Type,
		Title:           title,
		Year:            req.Year,
		Folder:          folder,
		Monitored:       monitored,
		MinAvailability: minAvail,
		ReleaseDate:     strings.TrimSpace(req.ReleaseDate),
		Quality:         quality,
		ProfileID:       profileID,
		Tags:            cleanStrings(req.Tags),
		MustContain:     cleanStrings(req.MustContain),
		MustNotContain:  cleanStrings(req.MustNotContain),
		ExternalIDs:     normalizeExternalIDs(req.ExternalIDs, req.IMDbID, parseAniListIDRaw(req.AniListID)),
		RootPath:        rootPath,
		PosterURL:       strings.TrimSpace(req.PosterURL),
		Overview:        strings.TrimSpace(req.Overview),
		Rating:          req.Rating,
		Notes:           strings.TrimSpace(req.Notes),
	}
	added, err := s.stateStore.AddMediaItem(item)
	if err != nil {
		if strings.Contains(err.Error(), "already exists") {
			return library.MediaItem{}, LibraryItemView{}, nil, "", &libraryRequestError{status: http.StatusConflict, msg: err.Error()}
		}
		return library.MediaItem{}, LibraryItemView{}, nil, "", err
	}
	item = added

	var grabbed *search.Release
	grabErr := ""
	if req.AutoGrabNow && s.tx != nil {
		rel, gerr := s.autoGrabLibraryItem(ctx, spec, item)
		if gerr != nil {
			grabErr = gerr.Error()
		} else {
			grabbed = rel
			if updated, uerr := s.stateStore.UpdateMediaItem(spec.Type, item.ID, func(it *library.MediaItem) error {
				it.LastGrabbedAt = time.Now().UTC()
				return nil
			}); uerr == nil {
				item = updated
			}
		}
	}

	files := library.ScanItemFiles(s.mediaMountRoot, spec, item)
	torrents := s.libraryTypeTorrents(ctx)
	view := s.buildLibraryItemView(spec, item, files, torrents)
	return item, view, grabbed, grabErr, nil
}

type libraryRequestError struct {
	status int
	msg    string
}

func (e *libraryRequestError) Error() string { return e.msg }

func libraryErrorStatus(err error) int {
	var re *libraryRequestError
	if errors.As(err, &re) {
		return re.status
	}
	if strings.Contains(err.Error(), "not found") {
		return http.StatusNotFound
	}
	if strings.Contains(err.Error(), "already exists") {
		return http.StatusConflict
	}
	if strings.Contains(err.Error(), "required") || strings.Contains(err.Error(), "invalid") {
		return http.StatusBadRequest
	}
	return http.StatusInternalServerError
}

func (s *Server) handleAddLibraryItem(w http.ResponseWriter, r *http.Request) {
	spec, ok := s.librarySpec(r)
	if !ok {
		s.writeLibrarySpecNotFound(w)
		return
	}
	var req libraryAddRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	_, view, grabbed, grabErr, err := s.addLibraryItemFromRequest(r.Context(), spec, req)
	if err != nil {
		writeErr(w, libraryErrorStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"item":       view,
		"grabbed":    grabbed,
		"grab_error": grabErr,
	})
}

func (s *Server) handleGetLibraryItem(w http.ResponseWriter, r *http.Request) {
	spec, ok := s.librarySpec(r)
	if !ok {
		s.writeLibrarySpecNotFound(w)
		return
	}
	id := r.PathValue("id")
	item, ok := s.stateStore.FindMediaItem(spec.Type, id)
	if !ok {
		writeErr(w, http.StatusNotFound, "library item not found")
		return
	}
	files := library.ScanItemFiles(s.mediaMountRoot, spec, item)
	torrents := s.libraryTypeTorrents(r.Context())
	view := s.buildLibraryItemView(spec, item, files, torrents)
	stSnap := s.stateStore.Snapshot()
	writeJSON(w, http.StatusOK, map[string]any{
		"type":           spec,
		"item":           view,
		"profiles":       stSnap.Profiles,
		"webdav_enabled": s.storageEnabled(),
	})
}

type libraryUpdateRequest struct {
	Monitored       *bool     `json:"monitored"`
	MinAvailability *string   `json:"min_availability"`
	ReleaseDate     *string   `json:"release_date"`
	Quality         *string   `json:"quality"`
	ProfileID       *string   `json:"profile_id"`
	Tags            *[]string `json:"tags"`
	MustContain     *[]string `json:"must_contain"`
	MustNotContain  *[]string `json:"must_not_contain"`
	Notes           *string   `json:"notes"`
	Folder          *string   `json:"folder"`
	RootPath        *string   `json:"root_path"`
}

func cleanRootPath(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", nil
	}
	for _, seg := range strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == ".." {
			return "", fmt.Errorf("invalid root_path: parent directory traversal is not allowed")
		}
	}
	if !filepath.IsAbs(p) && !strings.HasPrefix(p, "/") {
		return "", fmt.Errorf("invalid root_path: must be an absolute path")
	}
	return filepath.Clean(p), nil
}

func (s *Server) applyLibraryUpdate(spec library.TypeSpec, id string, req libraryUpdateRequest) (library.MediaItem, error) {
	return s.stateStore.UpdateMediaItem(spec.Type, id, func(it *library.MediaItem) error {
		if req.Monitored != nil {
			it.Monitored = *req.Monitored
		}
		if req.MinAvailability != nil {
			v := strings.ToLower(strings.TrimSpace(*req.MinAvailability))
			if v == "" {
				v = "released"
			}
			it.MinAvailability = v
		}
		if req.ReleaseDate != nil {
			it.ReleaseDate = strings.TrimSpace(*req.ReleaseDate)
		}
		if req.Quality != nil {
			q := strings.ToLower(strings.TrimSpace(*req.Quality))
			if q == "" {
				q = strings.ToLower(strings.TrimSpace(spec.DefaultQuality))
			}
			if q == "" {
				q = "1080p"
			}
			it.Quality = q
		}
		if req.ProfileID != nil {
			it.ProfileID = strings.TrimSpace(*req.ProfileID)
		}
		if req.Tags != nil {
			it.Tags = cleanStrings(*req.Tags)
		}
		if req.MustContain != nil {
			it.MustContain = cleanStrings(*req.MustContain)
		}
		if req.MustNotContain != nil {
			it.MustNotContain = cleanStrings(*req.MustNotContain)
		}
		if req.Notes != nil {
			it.Notes = strings.TrimSpace(*req.Notes)
		}
		if req.Folder != nil {
			if v := strings.TrimSpace(*req.Folder); v != "" {
				it.Folder = v
			}
		}
		if req.RootPath != nil {
			rp, err := cleanRootPath(*req.RootPath)
			if err != nil {
				return &libraryRequestError{status: http.StatusBadRequest, msg: err.Error()}
			}
			it.RootPath = rp
		}
		return nil
	})
}

func (s *Server) handleUpdateLibraryItem(w http.ResponseWriter, r *http.Request) {
	spec, ok := s.librarySpec(r)
	if !ok {
		s.writeLibrarySpecNotFound(w)
		return
	}
	var req libraryUpdateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	item, err := s.applyLibraryUpdate(spec, r.PathValue("id"), req)
	if err != nil {
		writeErr(w, libraryErrorStatus(err), err.Error())
		return
	}
	files := library.ScanItemFiles(s.mediaMountRoot, spec, item)
	torrents := s.libraryTypeTorrents(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"item": s.buildLibraryItemView(spec, item, files, torrents),
	})
}

func (s *Server) handleDeleteLibraryItem(w http.ResponseWriter, r *http.Request) {
	spec, ok := s.librarySpec(r)
	if !ok {
		s.writeLibrarySpecNotFound(w)
		return
	}
	id := r.PathValue("id")
	if err := s.stateStore.DeleteMediaItem(spec.Type, id); err != nil {
		writeErr(w, libraryErrorStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": id})
}

func (s *Server) handleBulkLibraryItems(w http.ResponseWriter, r *http.Request) {
	spec, ok := s.librarySpec(r)
	if !ok {
		s.writeLibrarySpecNotFound(w)
		return
	}
	var req struct {
		IDs             []string `json:"ids"`
		Monitored       *bool    `json:"monitored"`
		Quality         *string  `json:"quality"`
		ProfileID       *string  `json:"profile_id"`
		MinAvailability *string  `json:"min_availability"`
		AddTags         []string `json:"add_tags"`
		RemoveTags      []string `json:"remove_tags"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	idSet := make(map[string]bool, len(req.IDs))
	for _, id := range req.IDs {
		if id = strings.TrimSpace(id); id != "" {
			idSet[id] = true
		}
	}
	removeSet := make(map[string]bool, len(req.RemoveTags))
	for _, t := range cleanStrings(req.RemoveTags) {
		removeSet[strings.ToLower(t)] = true
	}
	addTags := cleanStrings(req.AddTags)
	updated := 0
	_, err := s.stateStore.Mutate(func(d *state.Data) error {
		for i := range d.MediaItems {
			item := &d.MediaItems[i]
			if item.Type != spec.Type || !idSet[item.ID] {
				continue
			}
			if req.Monitored != nil {
				item.Monitored = *req.Monitored
			}
			if req.Quality != nil {
				item.Quality = strings.ToLower(strings.TrimSpace(*req.Quality))
			}
			if req.ProfileID != nil {
				item.ProfileID = strings.TrimSpace(*req.ProfileID)
			}
			if req.MinAvailability != nil {
				v := strings.ToLower(strings.TrimSpace(*req.MinAvailability))
				if v == "" {
					v = "released"
				}
				item.MinAvailability = v
			}
			if len(removeSet) > 0 || len(addTags) > 0 {
				seen := map[string]bool{}
				tags := make([]string, 0, len(item.Tags)+len(addTags))
				for _, t := range item.Tags {
					t = strings.TrimSpace(t)
					if t == "" {
						continue
					}
					low := strings.ToLower(t)
					if removeSet[low] || seen[low] {
						continue
					}
					seen[low] = true
					tags = append(tags, t)
				}
				for _, t := range addTags {
					low := strings.ToLower(t)
					if removeSet[low] || seen[low] {
						continue
					}
					seen[low] = true
					tags = append(tags, t)
				}
				item.Tags = tags
			}
			updated++
		}
		return nil
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "updated": updated})
}

func (s *Server) handleImportLibraryItems(w http.ResponseWriter, r *http.Request) {
	spec, ok := s.librarySpec(r)
	if !ok {
		s.writeLibrarySpecNotFound(w)
		return
	}
	items := s.stateStore.MediaItemsByType(spec.Type)
	scan := library.ScanTypeDir(s.mediaMountRoot, spec)
	untracked := untrackedFromScan(scan, trackedKeysForItems(items))

	enrichCtx := r.Context()
	cancel := func() {}
	movieMetaAvailable := s.meta != nil || s.movieMetaSearch != nil
	if spec.Type == library.TypeMovie && movieMetaAvailable && len(untracked) > 0 {
		enrichCtx, cancel = context.WithTimeout(r.Context(), 20*time.Second)
	}
	defer cancel()

	added := make([]library.MediaItem, 0, len(untracked))
	for _, entry := range untracked {
		title, year := library.ParseFolderTitleYear(entry.Folder)
		if title == "" {
			title = entry.Title
		}
		if strings.TrimSpace(title) == "" {
			continue
		}
		item := library.MediaItem{
			ID:              library.Slug(spec.Type, title, year),
			Type:            spec.Type,
			Title:           title,
			Year:            year,
			Folder:          entry.Folder,
			Monitored:       true,
			MinAvailability: "released",
			Quality:         spec.DefaultQuality,
			ProfileID:       spec.DefaultProfileID,
		}
		if spec.Type == library.TypeMovie && movieMetaAvailable && enrichCtx.Err() == nil {
			results, err := s.searchLibraryMovieMeta(enrichCtx, title)
			if err == nil {
				var match *metadataMovieResult
				for i := range results {
					res := results[i]
					if library.NormalizeTitle(res.Title) != library.NormalizeTitle(title) {
						continue
					}
					if year > 0 && res.Year > 0 && res.Year != year {
						continue
					}
					match = &metadataMovieResult{imdb: res.IMDbID, anilist: res.AniListID, poster: res.PosterURL, overview: res.Overview, rating: res.Rating}
					break
				}
				if match == nil {
					for i := range results {
						res := results[i]
						if library.NormalizeTitle(res.Title) == library.NormalizeTitle(title) {
							match = &metadataMovieResult{imdb: res.IMDbID, anilist: res.AniListID, poster: res.PosterURL, overview: res.Overview, rating: res.Rating}
							break
						}
					}
				}
				if match != nil {
					item.PosterURL = match.poster
					item.Overview = match.overview
					item.Rating = match.rating
					anilistRaw := ""
					if match.anilist > 0 {
						anilistRaw = strconv.Itoa(match.anilist)
					}
					item.ExternalIDs = normalizeExternalIDs(nil, match.imdb, anilistRaw)
				}
			}
		}
		addedItem, err := s.stateStore.AddMediaItem(item)
		if err != nil {
			if !strings.Contains(err.Error(), "already exists") {
				log.Printf("library import %s: %v", entry.Folder, err)
			}
			continue
		}
		added = append(added, addedItem)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"imported": len(added),
		"items":    added,
	})
}

func (s *Server) searchLibraryMovieMeta(ctx context.Context, query string) ([]metadata.MovieDiscoverResult, error) {
	if s.movieMetaSearch != nil {
		return s.movieMetaSearch(ctx, query)
	}
	if s.meta == nil {
		return nil, nil
	}
	return s.meta.SearchMoviesMeta(ctx, query)
}

type metadataMovieResult struct {
	imdb     string
	anilist  int
	poster   string
	overview string
	rating   float64
}

// --- Rename preview / execute / auto-organize ---

type LibraryRenameCandidate struct {
	OldRelPath string `json:"old_rel_path"`
	NewRelPath string `json:"new_rel_path"`
	OldWebDAV  string `json:"old_webdav"`
	NewWebDAV  string `json:"new_webdav"`
	Seeding    bool   `json:"seeding"`
}

func librarySeedingMatch(torrents []transmission.Torrent, filename, rel string) bool {
	lowFile := strings.ToLower(strings.TrimSpace(filename))
	lowRel := strings.ToLower(filepath.ToSlash(strings.TrimSpace(rel)))
	for _, t := range torrents {
		if t.Status == 0 {
			continue
		}
		lowName := strings.ToLower(strings.TrimSpace(t.Name))
		if lowName == "" {
			continue
		}
		if lowFile != "" && (strings.Contains(lowFile, lowName) || strings.Contains(lowName, lowFile)) {
			return true
		}
		if lowRel != "" && (strings.Contains(lowRel, lowName) || strings.Contains(lowName, lowRel)) {
			return true
		}
	}
	return false
}

func buildLibraryRenamePlanForFiles(spec library.TypeSpec, item library.MediaItem, files []library.DiskFile, torrents []transmission.Torrent, davPrefix string) []LibraryRenameCandidate {
	if len(files) == 0 {
		return nil
	}
	targetFolder := item.Folder
	if spec.FormatFolder != nil {
		targetFolder = spec.FormatFolder(item.Title, item.Year)
	}
	baseDAV := strings.TrimRight(davPrefix, "/") + "/" + spec.SubDir
	existingRel := make(map[string]bool, len(files))
	for _, f := range files {
		existingRel[path.Clean(filepath.ToSlash(f.RelPath))] = true
		videoDir := path.Dir(filepath.ToSlash(f.RelPath))
		for _, rawSC := range f.Sidecars {
			scRel := path.Clean(filepath.ToSlash(rawSC))
			if !strings.Contains(scRel, "/") && videoDir != "." && videoDir != "" {
				scRel = path.Join(videoDir, scRel)
			}
			existingRel[scRel] = true
		}
	}
	plan := make([]LibraryRenameCandidate, 0)
	add := func(oldRel, newRel string, seeding bool) {
		oldRel = path.Clean(filepath.ToSlash(oldRel))
		newRel = path.Clean(filepath.ToSlash(newRel))
		if oldRel == newRel {
			return
		}
		if seeding && existingRel[newRel] {
			return
		}
		plan = append(plan, LibraryRenameCandidate{
			OldRelPath: oldRel,
			NewRelPath: newRel,
			OldWebDAV:  baseDAV + "/" + oldRel,
			NewWebDAV:  baseDAV + "/" + newRel,
			Seeding:    seeding,
		})
	}
	for _, f := range files {
		targetName := f.Filename
		if spec.FormatFilename != nil {
			targetName = spec.FormatFilename(item, f)
		}
		newRel := targetFolder + "/" + targetName
		videoSeeding := librarySeedingMatch(torrents, f.Filename, f.RelPath)
		add(f.RelPath, newRel, videoSeeding)

		oldStem := strings.TrimSuffix(f.Filename, filepath.Ext(f.Filename))
		targetStem := strings.TrimSuffix(targetName, filepath.Ext(targetName))
		videoDir := path.Dir(filepath.ToSlash(f.RelPath))
		for _, rawSC := range f.Sidecars {
			scRel := path.Clean(filepath.ToSlash(rawSC))
			if !strings.Contains(scRel, "/") && videoDir != "." && videoDir != "" {
				scRel = path.Join(videoDir, scRel)
			}
			baseName := path.Base(scRel)
			suffix := ""
			if strings.HasPrefix(strings.ToLower(baseName), strings.ToLower(oldStem)) {
				suffix = baseName[len(oldStem):]
			}
			if suffix == "" {
				suffix = filepath.Ext(baseName)
			}
			newSCName := targetStem + suffix
			newSCRel := path.Join(targetFolder, newSCName)
			scSeeding := videoSeeding || librarySeedingMatch(torrents, baseName, scRel)
			add(scRel, newSCRel, scSeeding)
		}
	}
	return plan
}

func isSubtitleExt(ext string) bool {
	switch strings.ToLower(strings.TrimSpace(ext)) {
	case ".srt", ".vtt", ".ass", ".ssa", ".sub", ".idx":
		return true
	default:
		return false
	}
}

func isSubsDirName(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "subs", "subtitles", "sub":
		return true
	default:
		return false
	}
}

func isIgnoredExtraDirName(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "subs", "subtitles", "sub", "sample", "samples", "extras", "featurettes":
		return true
	default:
		return false
	}
}

// collectNestedSubtitlesPlan preserves Subs/ / Subtitles/ folders and loose
// unmatched subtitle files inside nested release subdirectories beneath a
// library item folder, lifting them into <targetFolder>/Subs/ (or beside the
// media file) before any leftover junk release directory is pruned.
func collectNestedSubtitlesPlan(itemRoot string, spec library.TypeSpec, item library.MediaItem, torrents []transmission.Torrent, davPrefix string, existingPlan []LibraryRenameCandidate) []LibraryRenameCandidate {
	if !spec.SupportsSubtitles || strings.TrimSpace(itemRoot) == "" {
		return nil
	}
	targetFolder := strings.TrimSpace(item.Folder)
	if spec.FormatFolder != nil {
		targetFolder = spec.FormatFolder(item.Title, item.Year)
	}
	if targetFolder == "" {
		return nil
	}
	itemAbs := filepath.Join(itemRoot, spec.SubDir, filepath.FromSlash(targetFolder))
	entries, err := os.ReadDir(itemAbs)
	if err != nil {
		return nil
	}

	baseDAV := strings.TrimRight(davPrefix, "/") + "/" + spec.SubDir
	plannedOld := make(map[string]bool, len(existingPlan))
	plannedNew := make(map[string]bool, len(existingPlan))
	for _, c := range existingPlan {
		plannedOld[path.Clean(filepath.ToSlash(c.OldRelPath))] = true
		plannedNew[path.Clean(filepath.ToSlash(c.NewRelPath))] = true
	}

	targetSubsAbs := filepath.Join(itemAbs, "Subs")
	_, targetSubsStatErr := os.Stat(targetSubsAbs)
	targetSubsExists := targetSubsStatErr == nil
	targetSubsPlannedDir := false

	var extra []LibraryRenameCandidate
	for _, de := range entries {
		if !de.IsDir() {
			continue
		}
		subName := de.Name()
		if isIgnoredExtraDirName(subName) {
			continue
		}
		relSubDir := path.Clean(path.Join(targetFolder, subName))
		subAbs := filepath.Join(itemAbs, subName)
		subEntries, err := os.ReadDir(subAbs)
		if err != nil {
			continue
		}
		dirSeeding := librarySeedingMatch(torrents, subName, relSubDir)

		for _, se := range subEntries {
			seName := se.Name()
			if se.IsDir() && isSubsDirName(seName) {
				subsDirAbs := filepath.Join(subAbs, seName)
				var subFiles []string
				_ = filepath.WalkDir(subsDirAbs, func(p string, d fs.DirEntry, werr error) error {
					if werr != nil || d.IsDir() {
						return nil
					}
					if isSubtitleExt(filepath.Ext(d.Name())) {
						subFiles = append(subFiles, p)
					}
					return nil
				})
				if len(subFiles) == 0 {
					continue
				}
				sort.Strings(subFiles)

				oldSubsRel := path.Clean(path.Join(relSubDir, seName))
				newSubsRel := path.Clean(path.Join(targetFolder, "Subs"))
				if !dirSeeding && !targetSubsExists && !targetSubsPlannedDir && !plannedOld[oldSubsRel] {
					extra = append(extra, LibraryRenameCandidate{
						OldRelPath: oldSubsRel,
						NewRelPath: newSubsRel,
						OldWebDAV:  baseDAV + "/" + oldSubsRel,
						NewWebDAV:  baseDAV + "/" + newSubsRel,
						Seeding:    false,
					})
					plannedOld[oldSubsRel] = true
					plannedNew[newSubsRel] = true
					targetSubsPlannedDir = true
					continue
				}

				for _, sfAbs := range subFiles {
					relWithinSubs, rerr := filepath.Rel(subsDirAbs, sfAbs)
					if rerr != nil {
						continue
					}
					relWithinSubsSlash := path.Clean(filepath.ToSlash(relWithinSubs))
					oldRel := path.Clean(path.Join(oldSubsRel, relWithinSubsSlash))
					if plannedOld[oldRel] {
						continue
					}
					dstName := filepath.Base(sfAbs)
					if dirPart := path.Dir(relWithinSubsSlash); dirPart != "." && dirPart != "" {
						dstName = strings.ReplaceAll(dirPart, "/", "_") + "_" + dstName
					}
					newRel := path.Clean(path.Join(targetFolder, "Subs", dstName))
					if plannedNew[newRel] {
						continue
					}
					if _, serr := os.Stat(filepath.Join(itemRoot, spec.SubDir, filepath.FromSlash(newRel))); serr == nil {
						continue
					}
					extra = append(extra, LibraryRenameCandidate{
						OldRelPath: oldRel,
						NewRelPath: newRel,
						OldWebDAV:  baseDAV + "/" + oldRel,
						NewWebDAV:  baseDAV + "/" + newRel,
						Seeding:    dirSeeding || librarySeedingMatch(torrents, seName, oldRel),
					})
					plannedOld[oldRel] = true
					plannedNew[newRel] = true
				}
				continue
			}

			if !se.IsDir() && isSubtitleExt(filepath.Ext(seName)) {
				oldRel := path.Clean(path.Join(relSubDir, seName))
				if plannedOld[oldRel] {
					continue
				}
				newRel := path.Clean(path.Join(targetFolder, seName))
				if plannedNew[newRel] {
					continue
				}
				if _, serr := os.Stat(filepath.Join(itemRoot, spec.SubDir, filepath.FromSlash(newRel))); serr == nil {
					continue
				}
				extra = append(extra, LibraryRenameCandidate{
					OldRelPath: oldRel,
					NewRelPath: newRel,
					OldWebDAV:  baseDAV + "/" + oldRel,
					NewWebDAV:  baseDAV + "/" + newRel,
					Seeding:    dirSeeding || librarySeedingMatch(torrents, seName, oldRel),
				})
				plannedOld[oldRel] = true
				plannedNew[newRel] = true
			}
		}
	}
	return extra
}

func (s *Server) buildLibraryRenamePlan(ctx context.Context, spec library.TypeSpec, item library.MediaItem) []LibraryRenameCandidate {
	files := library.ScanItemFiles(s.mediaMountRoot, spec, item)
	if len(files) == 0 {
		return nil
	}
	var torrents []transmission.Torrent
	if s.tx != nil {
		torrents, _ = s.tx.List(ctx)
	}
	if spec.Type == library.TypeMovie && s.stateStore != nil {
		namingCfg := s.stateStore.Snapshot().Naming
		spec.FormatFilename = func(it library.MediaItem, f library.DiskFile) string {
			return naming.FormatMovieFilename(namingCfg, naming.MovieInput{
				Title:        it.Title,
				Year:         it.Year,
				QualityTitle: f.QualityTitle,
				Ext:          filepath.Ext(f.Filename),
			})
		}
	}
	plan := buildLibraryRenamePlanForFiles(spec, item, files, torrents, s.davPrefix())
	itemRoot := library.EffectiveRoot(s.mediaMountRoot, item)
	if subPlan := collectNestedSubtitlesPlan(itemRoot, spec, item, torrents, s.davPrefix(), plan); len(subPlan) > 0 {
		plan = append(plan, subPlan...)
	}
	return plan
}

func (s *Server) handleLibraryRenamePreview(w http.ResponseWriter, r *http.Request) {
	spec, ok := s.librarySpec(r)
	if !ok {
		s.writeLibrarySpecNotFound(w)
		return
	}
	item, ok := s.stateStore.FindMediaItem(spec.Type, r.PathValue("id"))
	if !ok {
		writeErr(w, http.StatusNotFound, "library item not found")
		return
	}
	plan := s.buildLibraryRenamePlan(r.Context(), spec, item)
	if plan == nil {
		plan = []LibraryRenameCandidate{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"webdav_enabled": s.storageEnabled(),
		"items":          plan,
	})
}

func (s *Server) executeLibraryRenamePlan(ctx context.Context, spec library.TypeSpec, plan []LibraryRenameCandidate) (renamed int, skippedSeeding int, errs []string) {
	if !s.storageEnabled() {
		return 0, 0, nil
	}
	movedPaths := make(map[string]bool, len(plan))
	// Track nested release subdirectories (depth >= 2 beneath spec.SubDir) that
	// had files flattened out of them so we can safely remove leftover junk folders.
	candidateDirs := map[string]bool{}
	blockedDirs := map[string]bool{}

	for _, it := range plan {
		srcDir := path.Dir(path.Clean(filepath.ToSlash(it.OldRelPath)))
		dstDir := path.Dir(path.Clean(filepath.ToSlash(it.NewRelPath)))
		isNestedSubdir := strings.Contains(srcDir, "/") && srcDir != dstDir && !strings.HasPrefix(srcDir, "..")
		if it.Seeding {
			// Active/seeding torrent directories must NEVER be pruned.
			if isNestedSubdir {
				blockedDirs[srcDir] = true
				if isSubsDirName(path.Base(srcDir)) {
					if parentDir := path.Dir(srcDir); strings.Contains(parentDir, "/") && !strings.HasPrefix(parentDir, "..") {
						blockedDirs[parentDir] = true
					}
				}
			}
			if !s.storageHardlinks() {
				skippedSeeding++
				continue
			}
			if err := s.storage.LinkOrMove(ctx, it.OldWebDAV, it.NewWebDAV); err != nil {
				if !errors.Is(err, os.ErrExist) {
					errs = append(errs, fmt.Sprintf("%s: %v", it.OldRelPath, err))
				}
			} else {
				renamed++
			}
			continue
		}
		if err := s.storage.Move(ctx, it.OldWebDAV, it.NewWebDAV); err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", it.OldRelPath, err))
			if isNestedSubdir {
				blockedDirs[srcDir] = true
				if isSubsDirName(path.Base(srcDir)) {
					if parentDir := path.Dir(srcDir); strings.Contains(parentDir, "/") && !strings.HasPrefix(parentDir, "..") {
						blockedDirs[parentDir] = true
					}
				}
			}
		} else {
			renamed++
			movedPaths[path.Clean(filepath.ToSlash(it.OldRelPath))] = true
			if isNestedSubdir {
				candidateDirs[srcDir] = true
				if isSubsDirName(path.Base(srcDir)) {
					if parentDir := path.Dir(srcDir); strings.Contains(parentDir, "/") && parentDir != dstDir && !strings.HasPrefix(parentDir, "..") {
						candidateDirs[parentDir] = true
					}
				}
			}
		}
	}

	if len(candidateDirs) > 0 {
		s.cleanupFlattenedReleaseDirs(ctx, spec, candidateDirs, blockedDirs, movedPaths)
	}
	return renamed, skippedSeeding, errs
}

// activeTorrentLocalDirs returns normalized local paths of active (non-stopped)
// torrent directories/roots so cleanup never prunes a folder while a torrent is
// still active or seeding inside it.
func (s *Server) activeTorrentLocalDirs(ctx context.Context) []string {
	if s.tx == nil {
		return nil
	}
	torrents, err := s.tx.List(ctx)
	if err != nil || len(torrents) == 0 {
		return nil
	}
	var dirs []string
	for _, t := range torrents {
		if t.Status == 0 {
			continue
		}
		dlDir := strings.TrimSpace(t.DownloadDir)
		if dlDir == "" {
			continue
		}
		localDir := dlDir
		if s.pathMapper != nil {
			localDir = s.pathMapper.ToLocal(localDir)
		}
		if s.store != nil {
			routerRoot := strings.TrimRight(filepath.ToSlash(s.store.RouterMediaRoot()), "/")
			mountRoot := strings.TrimRight(filepath.ToSlash(s.mediaMountRoot), "/")
			slashDir := filepath.ToSlash(localDir)
			if routerRoot != "" && mountRoot != "" && strings.HasPrefix(slashDir, routerRoot+"/") {
				localDir = mountRoot + strings.TrimPrefix(slashDir, routerRoot)
			}
		}
		localDir = filepath.Clean(localDir)
		dirs = append(dirs, localDir)
		if name := strings.TrimSpace(t.Name); name != "" {
			dirs = append(dirs, filepath.Clean(filepath.Join(localDir, name)))
		}
	}
	return dirs
}

func pathOverlapsActiveTorrent(absDir string, activeDirs []string) bool {
	if len(activeDirs) == 0 {
		return false
	}
	cleanDir := filepath.Clean(absDir)
	for _, ad := range activeDirs {
		if ad == "" {
			continue
		}
		if cleanDir == ad {
			return true
		}
		if strings.HasPrefix(cleanDir, ad+string(os.PathSeparator)) || strings.HasPrefix(ad, cleanDir+string(os.PathSeparator)) {
			return true
		}
	}
	return false
}

// cleanupFlattenedReleaseDirs deletes leftover nested multi-file torrent release
// subfolders (e.g. Movies/The Avengers (2012)/The.Avengers.2012.../) after all
// media and sidecar files have been flattened into the item folder, provided no
// unmoved media/subtitle files or active torrents remain inside the subfolder.
func (s *Server) cleanupFlattenedReleaseDirs(ctx context.Context, spec library.TypeSpec, candidateDirs, blockedDirs, movedPaths map[string]bool) {
	if !s.storageEnabled() || s.mediaMountRoot == "" {
		return
	}
	activeDirs := s.activeTorrentLocalDirs(ctx)
	keepExts := map[string]bool{}
	for _, e := range spec.Extensions {
		keepExts[strings.ToLower(e)] = true
	}
	for _, e := range spec.SidecarExtensions {
		keepExts[strings.ToLower(e)] = true
	}
	for _, e := range []string{".srt", ".vtt", ".ass", ".ssa", ".sub", ".idx"} {
		keepExts[e] = true
	}
	typeBase := filepath.Join(s.mediaMountRoot, spec.SubDir)
	baseDAV := strings.TrimRight(s.davPrefix(), "/") + "/" + spec.SubDir

	// Sort deepest paths first in case of nested subdirectories.
	dirs := make([]string, 0, len(candidateDirs))
	for d := range candidateDirs {
		if !blockedDirs[d] {
			dirs = append(dirs, d)
		}
	}
	sort.Slice(dirs, func(i, j int) bool {
		return len(dirs[i]) > len(dirs[j])
	})

	for _, relDir := range dirs {
		// Only clean up nested release subfolders (at least "<ItemFolder>/<ReleaseSubdir>").
		if !strings.Contains(relDir, "/") || strings.Contains(relDir, "..") {
			continue
		}
		absDir := filepath.Join(typeBase, filepath.FromSlash(relDir))
		if pathOverlapsActiveTorrent(absDir, activeDirs) {
			continue
		}
		if !dirSafeToPrune(absDir, typeBase, movedPaths, keepExts) {
			continue
		}
		davTarget := baseDAV + "/" + relDir
		if err := s.storage.Delete(ctx, davTarget); err != nil {
			log.Printf("flatten cleanup %s: %v", relDir, err)
		} else {
			log.Printf("flatten cleanup removed leftover release folder %s/%s", spec.SubDir, relDir)
		}
	}
}

// dirSafeToPrune reports whether absDir contains zero unmoved media or sidecar
// files (only moved files, empty dirs, Sample dirs, or junk release-note files).
func dirSafeToPrune(absDir, typeBase string, movedPaths, keepExts map[string]bool) bool {
	st, err := os.Stat(absDir)
	if err != nil || !st.IsDir() {
		return false
	}
	safe := true
	_ = filepath.WalkDir(absDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			safe = false
			return fs.SkipAll
		}
		if d.IsDir() {
			low := strings.ToLower(strings.TrimSpace(d.Name()))
			if p != absDir && (low == "sample" || low == "samples") {
				return fs.SkipDir
			}
			if p != absDir {
				if rel, rerr := filepath.Rel(typeBase, p); rerr == nil {
					if movedPaths[path.Clean(filepath.ToSlash(rel))] {
						return fs.SkipDir
					}
				}
			}
			return nil
		}
		rel, rerr := filepath.Rel(typeBase, p)
		if rerr != nil {
			safe = false
			return fs.SkipAll
		}
		relSlash := path.Clean(filepath.ToSlash(rel))
		if movedPaths[relSlash] {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(d.Name()))
		if keepExts[ext] {
			// Unmoved media or subtitle file still present — do not prune!
			safe = false
			return fs.SkipAll
		}
		return nil
	})
	return safe
}

func (s *Server) handleLibraryRenameExecute(w http.ResponseWriter, r *http.Request) {
	if !s.storageEnabled() {
		writeErr(w, http.StatusServiceUnavailable, "storage backend not configured")
		return
	}
	spec, ok := s.librarySpec(r)
	if !ok {
		s.writeLibrarySpecNotFound(w)
		return
	}
	item, ok := s.stateStore.FindMediaItem(spec.Type, r.PathValue("id"))
	if !ok {
		writeErr(w, http.StatusNotFound, "library item not found")
		return
	}
	plan := s.buildLibraryRenamePlan(r.Context(), spec, item)
	renamed, skippedSeeding, errs := s.executeLibraryRenamePlan(r.Context(), spec, plan)
	if errs == nil {
		errs = []string{}
	}
	if renamed > 0 {
		go s.triggerRescanWithPath(filepath.Join(library.EffectiveRoot(s.mediaMountRoot, item), spec.SubDir, item.Folder))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              len(errs) == 0,
		"renamed":         renamed,
		"skipped_seeding": skippedSeeding,
		"errors":          errs,
	})
}

func (s *Server) organizeLibrarySpec(ctx context.Context, spec library.TypeSpec) (renamed int, skippedSeeding int, errs []string) {
	if !s.storageEnabled() {
		return 0, 0, nil
	}
	items := s.stateStore.MediaItemsByType(spec.Type)
	if len(items) == 0 {
		return 0, 0, nil
	}
	scan := library.ScanTypeDir(s.mediaMountRoot, spec)
	var torrents []transmission.Torrent
	if s.tx != nil {
		torrents, _ = s.tx.List(ctx)
	}
	for _, item := range items {
		files := diskFilesFromScan(scan, spec, item)
		if len(files) == 0 {
			continue
		}
		plan := buildLibraryRenamePlanForFiles(spec, item, files, torrents, s.davPrefix())
		r, sk, es := s.executeLibraryRenamePlan(ctx, spec, plan)
		renamed += r
		skippedSeeding += sk
		errs = append(errs, es...)
	}
	return renamed, skippedSeeding, errs
}

// organizeLibraryItems renames every eligible library file across registered
// media types. It is a cheap no-op when auto-organize is disabled.
func (s *Server) organizeLibraryItems(ctx context.Context) int {
	if !s.stateStore.Snapshot().AutoOrganizeCompleted || !s.storageEnabled() || !scanner.IsMounted(s.mediaMountRoot) {
		return 0
	}
	total := 0
	for _, spec := range library.AllSpecs() {
		renamed, _, errs := s.organizeLibrarySpec(ctx, spec)
		total += renamed
		for _, e := range errs {
			log.Printf("library auto-organize %s: %s", spec.Type, e)
		}
	}
	return total
}

// --- Auto-grab / wanted / calendar support ---

func (s *Server) autoGrabLibraryItem(ctx context.Context, spec library.TypeSpec, item library.MediaItem) (*search.Release, error) {
	if s.tx == nil {
		return nil, errors.New("transmission not configured")
	}
	query := strings.TrimSpace(item.Title)
	if spec.FormatSearchQuery != nil {
		query = spec.FormatSearchQuery(item)
	} else if item.Year > 0 {
		query = fmt.Sprintf("%s %d", query, item.Year)
	}
	var prof *state.QualityProfile
	if item.ProfileID != "" {
		prof = s.stateStore.FindProfile(item.ProfileID)
	}
	quality := strings.ToLower(strings.TrimSpace(item.Quality))
	if quality == "" && prof != nil {
		quality = strings.ToLower(strings.TrimSpace(prof.TargetQuality))
	}
	mustContain := append([]string(nil), item.MustContain...)
	if quality != "" && quality != "any" {
		for _, part := range strings.Split(quality, "-") {
			part = strings.TrimSpace(part)
			if part != "" {
				mustContain = append(mustContain, part)
			}
		}
		if prof == nil {
			prof = &state.QualityProfile{
				ID:            "library-" + string(spec.Type),
				Name:          "Library " + string(spec.Type),
				TargetQuality: quality,
				MinSeeders:    1,
			}
		} else if !strings.Contains(quality, "-") {
			cp := *prof
			cp.TargetQuality = quality
			prof = &cp
		}
	}
	kind := "movie"
	if spec.Type != library.TypeMovie {
		kind = string(spec.Type)
	}
	stSnap := s.stateStore.Snapshot()
	srchRes := s.multiSearch(ctx, search.MultiSearchRequest{
		Query:          query,
		Kind:           kind,
		IMDbID:         externalID(item, "imdb"),
		Year:           item.Year,
		Enabled:        stSnap.Indexers,
		Scoring:        stSnap.Scoring,
		Profile:        prof,
		MustContain:    mustContain,
		MustNotContain: item.MustNotContain,
		Blocked:        s.stateStore.BlockedHashes(),
	})
	var best *search.Release
	for i := range srchRes.Releases {
		if !srchRes.Releases[i].Rejected && srchRes.Releases[i].DownloadURL != "" {
			best = &srchRes.Releases[i]
			break
		}
	}
	if best == nil {
		return nil, fmt.Errorf("no eligible release passed scoring/blocklist across %d candidates", len(srchRes.Releases))
	}
	movieTitle := strings.TrimSpace(item.Title)
	if spec.FormatFolder != nil {
		movieTitle = spec.FormatFolder(item.Title, item.Year)
	} else if item.Year > 0 {
		movieTitle = fmt.Sprintf("%s (%d)", movieTitle, item.Year)
	}
	if _, _, status, err := s.doGrab(ctx, grabReq{
		URL:        best.DownloadURL,
		MovieTitle: movieTitle,
		Label:      best.Title,
	}); err != nil {
		return nil, fmt.Errorf("grab %q failed (HTTP %d): %w", best.Title, status, err)
	}
	return best, nil
}

// CheckLibraryItems checks monitored library items of one media type and
// attempts one best-effort auto-grab for missing or cutoff-unmet items.
func (s *Server) CheckLibraryItems(ctx context.Context, t library.MediaType) (checked int, grabbed []string, errs []string) {
	checked = 0
	grabbed = []string{}
	errs = []string{}
	if s.tx == nil || !scanner.IsMounted(s.mediaMountRoot) {
		return checked, grabbed, errs
	}
	spec, ok := library.GetSpec(t)
	if !ok {
		return checked, grabbed, errs
	}
	items := s.stateStore.MediaItemsByType(t)
	if len(items) == 0 {
		return checked, grabbed, errs
	}
	scan := library.ScanTypeDir(s.mediaMountRoot, spec)
	var torrents []transmission.Torrent
	if list, err := s.tx.List(ctx); err == nil {
		torrents = list
	}
	now := time.Now().UTC()
	cooldownHours := s.stateStore.Snapshot().General.WantedCooldownHours
	if cooldownHours <= 0 {
		cooldownHours = 12
	}
	cooldown := time.Duration(cooldownHours) * time.Hour
	for _, item := range items {
		if !item.Monitored {
			continue
		}
		if !library.IsAvailable(item, now) {
			continue
		}
		if !item.LastGrabbedAt.IsZero() && now.Sub(item.LastGrabbedAt) < cooldown {
			continue
		}
		files := diskFilesFromScan(scan, spec, item)
		targetQ := s.libraryTargetQuality(spec, item)
		needsGrab := len(files) == 0
		if !needsGrab {
			if !spec.SupportsUpgrades || !library.IsCutoffUnmet(targetQ, files) {
				continue
			}
			needsGrab = true
		}
		if needsGrab && matchLibraryTorrent(torrents, spec, item) != nil {
			continue
		}
		if !needsGrab {
			continue
		}
		checked++
		if _, err := s.autoGrabLibraryItem(ctx, spec, item); err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", item.Title, err))
			continue
		}
		stamp := time.Now().UTC()
		if _, err := s.stateStore.UpdateMediaItem(t, item.ID, func(it *library.MediaItem) error {
			it.LastGrabbedAt = stamp
			return nil
		}); err != nil {
			errs = append(errs, fmt.Sprintf("%s: state save failed: %v", item.Title, err))
		}
		grabbed = append(grabbed, item.Title)
	}
	return checked, grabbed, errs
}

func (s *Server) handleGrabAllLibraryItems(w http.ResponseWriter, r *http.Request) {
	spec, ok := s.librarySpec(r)
	if !ok {
		s.writeLibrarySpecNotFound(w)
		return
	}
	checked, grabbed, errs := s.CheckLibraryItems(r.Context(), spec.Type)
	if grabbed == nil {
		grabbed = []string{}
	}
	if errs == nil {
		errs = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"checked": checked,
		"grabbed": grabbed,
		"errors":  errs,
	})
}

// LibraryWantedItem is the wanted/cutoff view of a managed library item.
type LibraryWantedItem struct {
	library.MediaItem
	IMDbID         string `json:"imdb_id,omitempty"`
	AniListID      int    `json:"anilist_id,omitempty"`
	QualityTitle   string `json:"quality_title,omitempty"`
	CurrentQuality string `json:"current_quality,omitempty"`
	TargetQuality  string `json:"target_quality,omitempty"`
	DownloadDir    string `json:"download_dir,omitempty"`
	SearchQuery    string `json:"search_query,omitempty"`
}

func (s *Server) buildLibraryWanted(torrents []transmission.Torrent) (missing []LibraryWantedItem, cutoff []LibraryWantedItem) {
	missing = []LibraryWantedItem{}
	cutoff = []LibraryWantedItem{}
	now := time.Now().UTC()
	for _, spec := range library.AllSpecs() {
		if !spec.SupportsUpgrades {
			continue
		}
		items := s.stateStore.MediaItemsByType(spec.Type)
		if len(items) == 0 {
			continue
		}
		scan := library.ScanTypeDir(s.mediaMountRoot, spec)
		for _, item := range items {
			if !item.Monitored {
				continue
			}
			if !library.IsAvailable(item, now) {
				continue
			}
			files := diskFilesFromScan(scan, spec, item)
			targetQ := s.libraryTargetQuality(spec, item)
			imdb, anilist := flatExternalIDs(item)
			query := strings.TrimSpace(item.Title)
			if spec.FormatSearchQuery != nil {
				query = spec.FormatSearchQuery(item)
			}
			base := LibraryWantedItem{
				MediaItem:     item,
				IMDbID:        imdb,
				AniListID:     anilist,
				TargetQuality: targetQ,
				DownloadDir:   s.libraryDownloadDir(spec, item),
				SearchQuery:   query,
			}
			if len(files) == 0 {
				if matchLibraryTorrent(torrents, spec, item) != nil {
					continue
				}
				if base.QualityTitle == "" {
					base.QualityTitle = item.Quality
				}
				missing = append(missing, base)
				continue
			}
			if !spec.SupportsUpgrades || !library.IsCutoffUnmet(targetQ, files) {
				continue
			}
			best := bestDiskFile(files)
			base.QualityTitle = best.QualityTitle
			if base.QualityTitle == "" {
				base.QualityTitle = best.Quality
			}
			base.CurrentQuality = best.Quality
			if base.CurrentQuality == "" {
				base.CurrentQuality = base.QualityTitle
			}
			cutoff = append(cutoff, base)
		}
	}
	sort.Slice(missing, func(i, j int) bool {
		return strings.ToLower(missing[i].Title) < strings.ToLower(missing[j].Title)
	})
	sort.Slice(cutoff, func(i, j int) bool {
		return strings.ToLower(cutoff[i].Title) < strings.ToLower(cutoff[j].Title)
	})
	return missing, cutoff
}

func parseLibraryReleaseDate(raw string) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse("2006-01-02", raw); err == nil {
		return t.UTC(), true
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.UTC(), true
	}
	return time.Time{}, false
}

func (s *Server) libraryCalendarEvents(now, from, to time.Time, includeUnmonitored bool, torrents []transmission.Torrent) []CalendarEvent {
	out := make([]CalendarEvent, 0)
	for _, spec := range library.AllSpecs() {
		if !spec.SupportsCalendar {
			continue
		}
		items := s.stateStore.MediaItemsByType(spec.Type)
		if len(items) == 0 {
			continue
		}
		var scan map[string][]library.DiskFile
		scanDone := false
		for _, item := range items {
			if !item.Monitored && !includeUnmonitored {
				continue
			}
			relDate, ok := parseLibraryReleaseDate(item.ReleaseDate)
			if !ok || relDate.Before(from) || relDate.After(to) {
				continue
			}
			if !scanDone {
				scan = library.ScanTypeDir(s.mediaMountRoot, spec)
				scanDone = true
			}
			files := diskFilesFromScan(scan, spec, item)
			status := "unaired"
			pct := 0.0
			if len(files) > 0 {
				status = "downloaded"
				pct = 1.0
			} else if tor := matchLibraryTorrent(torrents, spec, item); tor != nil {
				status = "downloading"
				pct = tor.PercentDone
			} else if relDate.Before(now) {
				status = "missing"
			}
			imdb, _ := flatExternalIDs(item)
			dateStr := relDate.Format("2006-01-02")
			out = append(out, CalendarEvent{
				SeriesID:    item.ID,
				SeriesTitle: item.Title,
				Kind:        watchlist.Kind(spec.Type),
				PosterURL:   item.PosterURL,
				IMDbID:      imdb,
				Year:        item.Year,
				Title:       "Movie Release",
				AirTime:     dateStr + "T00:00:00Z",
				AirDate:     dateStr,
				Status:      status,
				PercentDone: pct,
				DownloadDir: s.libraryDownloadDir(spec, item),
			})
		}
	}
	return out
}

func escapeLibraryICS(s string) string {
	s = strings.ReplaceAll(s, "\\", "\\\\")
	s = strings.ReplaceAll(s, ";", "\\;")
	s = strings.ReplaceAll(s, ",", "\\,")
	s = strings.ReplaceAll(s, "\n", "\\n")
	return s
}

func (s *Server) libraryICSFragment(now time.Time) string {
	from := now.AddDate(0, 0, -14)
	to := now.AddDate(0, 0, 90)
	var b strings.Builder
	for _, spec := range library.AllSpecs() {
		if !spec.SupportsCalendar {
			continue
		}
		items := s.stateStore.MediaItemsByType(spec.Type)
		for _, item := range items {
			if !item.Monitored {
				continue
			}
			relDate, ok := parseLibraryReleaseDate(item.ReleaseDate)
			if !ok || relDate.Before(from) || relDate.After(to) {
				continue
			}
			start := relDate.UTC()
			end := start.Add(time.Hour)
			summary := "Movie Release - " + item.Title
			if item.Year > 0 {
				summary = fmt.Sprintf("Movie Release - %s (%d)", item.Title, item.Year)
			}
			b.WriteString("BEGIN:VEVENT\r\n")
			b.WriteString(fmt.Sprintf("UID:flintarr-library-%s-%s@flintarr.local\r\n", spec.Type, item.ID))
			b.WriteString("DTSTAMP:" + now.UTC().Format("20060102T150405Z") + "\r\n")
			b.WriteString("DTSTART:" + start.Format("20060102T150405Z") + "\r\n")
			b.WriteString("DTEND:" + end.Format("20060102T150405Z") + "\r\n")
			b.WriteString("SUMMARY:" + escapeLibraryICS(summary) + "\r\n")
			b.WriteString("DESCRIPTION:" + escapeLibraryICS(fmt.Sprintf("Flintarr (%s) - %s", spec.Type, item.Title)) + "\r\n")
			b.WriteString("END:VEVENT\r\n")
		}
	}
	return b.String()
}

func (s *Server) injectLibraryICS(ics string, now time.Time) string {
	extra := s.libraryICSFragment(now)
	if extra == "" {
		return ics
	}
	idx := strings.LastIndex(ics, "END:VCALENDAR")
	if idx < 0 {
		return ics
	}
	return ics[:idx] + extra + ics[idx:]
}

// --- Legacy wanted-movie compatibility helpers ---

func (s *Server) libraryItemToWantedMovie(item library.MediaItem) state.WantedMovie {
	imdb, anilist := flatExternalIDs(item)
	return state.WantedMovie{
		ID:            item.ID,
		Title:         item.Title,
		Year:          item.Year,
		IMDbID:        imdb,
		PosterURL:     item.PosterURL,
		Rating:        item.Rating,
		Notes:         item.Notes,
		Monitored:     item.Monitored,
		Quality:       item.Quality,
		ProfileID:     item.ProfileID,
		AniListID:     anilist,
		Overview:      item.Overview,
		LastGrabbedAt: item.LastGrabbedAt,
		AddedAt:       item.AddedAt,
	}
}

func isMovieInLibraryItems(items []library.MediaItem, title, imdbID string, year int) bool {
	titleKey := movieTitleKey(title, year)
	imdb := strings.TrimSpace(imdbID)
	for _, item := range items {
		extIMDb := itsImdb(item)
		if imdb != "" && extIMDb != "" && strings.EqualFold(strings.TrimSpace(extIMDb), imdb) {
			return true
		}
		if titleKey == "" {
			continue
		}
		if movieTitleKey(item.Title, item.Year) != titleKey {
			continue
		}
		if item.Year > 0 && year > 0 && item.Year != year {
			continue
		}
		return true
	}
	return false
}

func itsImdb(item library.MediaItem) string {
	if item.ExternalIDs == nil {
		return ""
	}
	return item.ExternalIDs["imdb"]
}
