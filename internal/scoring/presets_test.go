package scoring

import (
	"reflect"
	"testing"

	"github.com/andreisugu/flintarr/internal/state"
)

func TestBuiltinPresetsValidateAndShape(t *testing.T) {
	presets := BuiltinPresets()
	if len(presets) != 5 {
		t.Fatalf("expected 5 builtin presets, got %d", len(presets))
	}

	want := map[string]struct {
		category string
		quality  string
	}{
		"compact-1080p-hevc": {"general", "1080p"},
		"anime-dual-audio":   {"anime", "1080p"},
		"tv-1080p-webdl":     {"tv", "1080p"},
		"movie-1080p-bluray": {"movies", "1080p"},
		"uhd-4k-hdr":         {"movies", "2160p"},
	}

	seen := make(map[string]bool)
	for _, p := range presets {
		if p.ID == "" || p.Name == "" {
			t.Errorf("preset missing id or name: %+v", p)
		}
		if seen[p.ID] {
			t.Errorf("duplicate preset id %q", p.ID)
		}
		seen[p.ID] = true

		exp, ok := want[p.ID]
		if !ok {
			t.Errorf("unexpected preset id %q", p.ID)
			continue
		}
		if p.Category != exp.category {
			t.Errorf("preset %q category = %q, want %q", p.ID, p.Category, exp.category)
		}
		if p.Profile.ID != p.ID {
			t.Errorf("preset %q profile ID = %q, want %q", p.ID, p.Profile.ID, p.ID)
		}
		if p.Profile.TargetQuality != exp.quality {
			t.Errorf("preset %q target quality = %q, want %q", p.ID, p.Profile.TargetQuality, exp.quality)
		}
		if err := ValidateFormats(p.CustomFormats); err != nil {
			t.Errorf("preset %q has invalid custom formats: %v", p.ID, err)
		}
	}
	for id := range want {
		if !seen[id] {
			t.Errorf("missing expected preset %q", id)
		}
	}

	// Verify the specified custom formats and scores.
	byID := make(map[string]ProfilePreset, len(presets))
	for _, p := range presets {
		byID[p.ID] = p
	}
	assertFormat := func(presetID, formatID string, score int) {
		t.Helper()
		p := byID[presetID]
		for _, f := range p.CustomFormats {
			if f.ID == formatID {
				if f.Score != score {
					t.Errorf("preset %q format %q score = %d, want %d", presetID, formatID, f.Score, score)
				}
				return
			}
		}
		t.Errorf("preset %q missing custom format %q", presetID, formatID)
	}
	assertFormat("compact-1080p-hevc", "cf-remux-penalty", -200)
	assertFormat("compact-1080p-hevc", "cf-x264-large", -40)
	assertFormat("movie-1080p-bluray", "cf-bluray", 65)
	assertFormat("uhd-4k-hdr", "cf-hdr-dv", 75)
	assertFormat("uhd-4k-hdr", "cf-atmos", 40)
}

func TestFindPresetDeepCopy(t *testing.T) {
	p, ok := FindPreset("compact-1080p-hevc")
	if !ok {
		t.Fatal("expected compact-1080p-hevc preset")
	}
	if _, ok := FindPreset("does-not-exist"); ok {
		t.Fatal("unknown preset should not be found")
	}

	p.Name = "mutated"
	p.Profile.Name = "mutated"
	p.Profile.MustContain = append(p.Profile.MustContain, "MUTATED")
	p.Profile.ScoreOverrides["cf-hevc"] = -999
	p.Profile.ScoreOverrides["injected"] = 1
	p.CustomFormats[0].Score = 12345

	again, ok := FindPreset("compact-1080p-hevc")
	if !ok {
		t.Fatal("expected preset to still exist")
	}
	if again.Name != "Compact 1080p HEVC (< 1 GB)" {
		t.Errorf("name mutated: %q", again.Name)
	}
	if again.Profile.Name != "Compact 1080p HEVC (< 1 GB)" {
		t.Errorf("profile name mutated: %q", again.Profile.Name)
	}
	if len(again.Profile.MustContain) != 0 {
		t.Errorf("MustContain mutated: %v", again.Profile.MustContain)
	}
	if again.Profile.ScoreOverrides["cf-hevc"] != 90 {
		t.Errorf("cf-hevc override mutated: %d", again.Profile.ScoreOverrides["cf-hevc"])
	}
	if _, exists := again.Profile.ScoreOverrides["injected"]; exists {
		t.Error("injected score override leaked into builtin")
	}
	if again.CustomFormats[0].Score != -200 {
		t.Errorf("custom format score mutated: %d", again.CustomFormats[0].Score)
	}

	// Mutating a slice returned by BuiltinPresets must not affect later calls.
	all := BuiltinPresets()
	all[0].Profile.ScoreOverrides["cf-hevc"] = 777
	fresh := BuiltinPresets()
	if fresh[0].Profile.ScoreOverrides["cf-hevc"] != 90 {
		t.Error("mutating BuiltinPresets result affected subsequent call")
	}
}

func TestApplyPresetIdempotent(t *testing.T) {
	d := &state.Data{
		Scoring:  state.DefaultScoring(),
		Profiles: state.DefaultProfiles(),
	}
	beforeFormats := len(d.Scoring.Formats)
	beforeProfiles := len(d.Profiles)

	applied, err := ApplyPreset(d, "uhd-4k-hdr")
	if err != nil {
		t.Fatalf("ApplyPreset: %v", err)
	}
	if applied.ID != "uhd-4k-hdr" || applied.TargetQuality != "2160p" {
		t.Fatalf("unexpected applied profile: %+v", applied)
	}
	if len(d.Scoring.Formats) != beforeFormats+2 {
		t.Fatalf("formats len = %d, want %d", len(d.Scoring.Formats), beforeFormats+2)
	}
	if len(d.Profiles) != beforeProfiles+1 {
		t.Fatalf("profiles len = %d, want %d", len(d.Profiles), beforeProfiles+1)
	}

	// Applying a second time must neither duplicate formats nor profiles, and
	// must replace the existing profile entry in place.
	appliedAgain, err := ApplyPreset(d, "uhd-4k-hdr")
	if err != nil {
		t.Fatalf("second ApplyPreset: %v", err)
	}
	if !reflect.DeepEqual(applied, appliedAgain) {
		t.Errorf("applied profiles differ between calls: %+v vs %+v", applied, appliedAgain)
	}
	if len(d.Scoring.Formats) != beforeFormats+2 {
		t.Errorf("formats duplicated on re-apply: len = %d", len(d.Scoring.Formats))
	}
	if len(d.Profiles) != beforeProfiles+1 {
		t.Errorf("profiles duplicated on re-apply: len = %d", len(d.Profiles))
	}
	countHDR, countAtmos, countProfile := 0, 0, 0
	for _, f := range d.Scoring.Formats {
		switch f.ID {
		case "cf-hdr-dv":
			countHDR++
		case "cf-atmos":
			countAtmos++
		}
	}
	for _, p := range d.Profiles {
		if p.ID == "uhd-4k-hdr" {
			countProfile++
			if p.ScoreOverrides["cf-2160p"] != 180 {
				t.Errorf("cf-2160p override = %d, want 180", p.ScoreOverrides["cf-2160p"])
			}
		}
	}
	if countHDR != 1 || countAtmos != 1 || countProfile != 1 {
		t.Errorf("unexpected counts: hdr=%d atmos=%d profile=%d", countHDR, countAtmos, countProfile)
	}
}

func TestApplyPresetEmptyStateAndUnknown(t *testing.T) {
	d := &state.Data{}
	profile, err := ApplyPreset(d, "compact-1080p-hevc")
	if err != nil {
		t.Fatalf("ApplyPreset on empty state: %v", err)
	}
	if profile.ID != "compact-1080p-hevc" {
		t.Errorf("unexpected profile ID %q", profile.ID)
	}
	if len(d.Profiles) != 1 {
		t.Errorf("expected 1 profile, got %d", len(d.Profiles))
	}
	if len(d.Scoring.Formats) != 2 {
		t.Errorf("expected 2 custom formats, got %d", len(d.Scoring.Formats))
	}

	snapshotFormats := append([]state.CustomFormat(nil), d.Scoring.Formats...)
	snapshotProfiles := append([]state.QualityProfile(nil), d.Profiles...)
	if _, err := ApplyPreset(d, "no-such-preset"); err == nil {
		t.Fatal("expected error for unknown preset")
	}
	if !reflect.DeepEqual(d.Scoring.Formats, snapshotFormats) {
		t.Error("unknown preset modified formats")
	}
	if !reflect.DeepEqual(d.Profiles, snapshotProfiles) {
		t.Error("unknown preset modified profiles")
	}
}
