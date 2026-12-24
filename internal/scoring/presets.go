package scoring

import (
	"fmt"

	"github.com/andreisugu/flintarr/internal/state"
)

// ProfilePreset is a reusable, TRaSH-inspired combination of a quality profile
// and the custom formats it depends on. Presets reference only generic
// technical codec/source patterns; they never encode release groups or
// site-specific trackers.
type ProfilePreset struct {
	ID            string               `json:"id"`
	Name          string               `json:"name"`
	Description   string               `json:"description"`
	Category      string               `json:"category"` // "anime" | "movies" | "tv" | "general"
	Profile       state.QualityProfile `json:"profile"`
	CustomFormats []state.CustomFormat `json:"custom_formats,omitempty"`
}

// BuiltinPresets returns the built-in profile presets. Callers receive fresh
// deep copies and may modify them freely.
func BuiltinPresets() []ProfilePreset {
	presets := []ProfilePreset{
		{
			ID:          "compact-1080p-hevc",
			Name:        "Compact 1080p HEVC (< 1 GB)",
			Description: "Favours efficient HEVC encodes at 1080p while penalising large remuxes and x264 BluRay rips.",
			Category:    "general",
			Profile: state.QualityProfile{
				ID:            "compact-1080p-hevc",
				Name:          "Compact 1080p HEVC (< 1 GB)",
				TargetQuality: "1080p",
				MinSeeders:    1,
				MinScore:      0,
				ScoreOverrides: map[string]int{
					"cf-hevc":  90,
					"cf-1080p": 100,
				},
			},
			CustomFormats: []state.CustomFormat{
				{ID: "cf-remux-penalty", Name: "REMUX Penalty", Pattern: `(?i)\bREMUX\b`, Score: -200, Enabled: true},
				{ID: "cf-x264-large", Name: "x264 BluRay/Rip Penalty", Pattern: `(?i)\b(BluRay|BDRip)\b.*\b(x264|H\.?264)\b`, Score: -40, Enabled: true},
			},
		},
		{
			ID:          "anime-dual-audio",
			Name:        "Anime 1080p Dual-Audio / Multi-Sub",
			Description: "Prefers multi-subtitle or dual-audio 1080p releases, with WEB-DL and HEVC bonuses.",
			Category:    "anime",
			Profile: state.QualityProfile{
				ID:            "anime-dual-audio",
				Name:          "Anime 1080p Dual-Audio / Multi-Sub",
				TargetQuality: "1080p",
				MinSeeders:    1,
				MinScore:      0,
				ScoreOverrides: map[string]int{
					"cf-multisub": 80,
					"cf-webdl":    50,
					"cf-1080p":    100,
					"cf-hevc":     45,
				},
			},
		},
		{
			ID:          "tv-1080p-webdl",
			Name:        "TV 1080p WEB-DL",
			Description: "Standard 1080p TV profile favouring WEB-DL and PROPER/REPACK releases.",
			Category:    "tv",
			Profile: state.QualityProfile{
				ID:            "tv-1080p-webdl",
				Name:          "TV 1080p WEB-DL",
				TargetQuality: "1080p",
				MinSeeders:    1,
				MinScore:      0,
				ScoreOverrides: map[string]int{
					"cf-webdl":  80,
					"cf-proper": 40,
					"cf-1080p":  100,
					"cf-webrip": 20,
				},
			},
		},
		{
			ID:          "movie-1080p-bluray",
			Name:        "Movies 1080p BluRay / WEB-DL",
			Description: "Balanced 1080p movie profile favouring BluRay encodes and WEB-DL sources.",
			Category:    "movies",
			Profile: state.QualityProfile{
				ID:            "movie-1080p-bluray",
				Name:          "Movies 1080p BluRay / WEB-DL",
				TargetQuality: "1080p",
				MinSeeders:    1,
				MinScore:      0,
				ScoreOverrides: map[string]int{
					"cf-webdl": 50,
					"cf-1080p": 100,
					"cf-hevc":  40,
				},
			},
			CustomFormats: []state.CustomFormat{
				{ID: "cf-bluray", Name: "BluRay / BDRip", Pattern: `(?i)\b(Blu[- .]?Ray|BDRip|BRRip)\b`, Score: 65, Enabled: true},
			},
		},
		{
			ID:          "uhd-4k-hdr",
			Name:        "4K UHD HDR / Dolby Vision",
			Description: "4K 2160p profile favouring HDR/Dolby Vision video and immersive audio formats.",
			Category:    "movies",
			Profile: state.QualityProfile{
				ID:            "uhd-4k-hdr",
				Name:          "4K UHD HDR / Dolby Vision",
				TargetQuality: "2160p",
				MinSeeders:    1,
				MinScore:      0,
				ScoreOverrides: map[string]int{
					"cf-2160p": 180,
					"cf-1080p": 40,
				},
			},
			CustomFormats: []state.CustomFormat{
				{ID: "cf-hdr-dv", Name: "HDR / Dolby Vision", Pattern: `(?i)\b(HDR10\+?|Dolby[- .]?Vision|\bDV\b|DoVi)\b`, Score: 75, Enabled: true},
				{ID: "cf-atmos", Name: "Atmos / TrueHD / DTS-HD", Pattern: `(?i)\b(Atmos|TrueHD|DTS-HD)\b`, Score: 40, Enabled: true},
			},
		},
	}
	for i := range presets {
		presets[i] = clonePreset(presets[i])
	}
	return presets
}

func cloneProfile(p state.QualityProfile) state.QualityProfile {
	out := p
	if p.MustContain != nil {
		out.MustContain = append([]string(nil), p.MustContain...)
	}
	if p.MustNotContain != nil {
		out.MustNotContain = append([]string(nil), p.MustNotContain...)
	}
	if p.ScoreOverrides != nil {
		out.ScoreOverrides = make(map[string]int, len(p.ScoreOverrides))
		for k, v := range p.ScoreOverrides {
			out.ScoreOverrides[k] = v
		}
	}
	return out
}

func clonePreset(p ProfilePreset) ProfilePreset {
	out := p
	out.Profile = cloneProfile(p.Profile)
	if p.CustomFormats != nil {
		out.CustomFormats = append([]state.CustomFormat(nil), p.CustomFormats...)
	}
	return out
}

// FindPreset looks up a built-in preset by ID and returns a deep copy so
// callers cannot mutate the built-in definitions.
func FindPreset(id string) (ProfilePreset, bool) {
	for _, p := range BuiltinPresets() {
		if p.ID == id {
			return clonePreset(p), true
		}
	}
	return ProfilePreset{}, false
}

// ApplyPreset appends any custom formats required by the preset that are not
// already present in d.Scoring.Formats, upserts the preset's profile into
// d.Profiles, and returns the applied profile.
func ApplyPreset(d *state.Data, presetID string) (state.QualityProfile, error) {
	if d == nil {
		return state.QualityProfile{}, fmt.Errorf("scoring: cannot apply preset %q to nil state", presetID)
	}
	preset, ok := FindPreset(presetID)
	if !ok {
		return state.QualityProfile{}, fmt.Errorf("scoring: unknown profile preset %q", presetID)
	}

	existingFormats := make(map[string]struct{}, len(d.Scoring.Formats))
	for _, f := range d.Scoring.Formats {
		existingFormats[f.ID] = struct{}{}
	}
	for _, f := range preset.CustomFormats {
		if _, exists := existingFormats[f.ID]; exists {
			continue
		}
		d.Scoring.Formats = append(d.Scoring.Formats, f)
		existingFormats[f.ID] = struct{}{}
	}

	profile := cloneProfile(preset.Profile)
	replaced := false
	for i := range d.Profiles {
		if d.Profiles[i].ID == profile.ID {
			d.Profiles[i] = cloneProfile(profile)
			replaced = true
			break
		}
	}
	if !replaced {
		d.Profiles = append(d.Profiles, cloneProfile(profile))
	}
	return profile, nil
}
