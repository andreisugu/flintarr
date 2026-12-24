package scoring

import (
	"testing"

	"github.com/andreisugu/flintarr/internal/state"
)

func TestEvaluatePrefersQualityAndBlocksBadReleases(t *testing.T) {
	cfg := state.DefaultScoring()

	good := Evaluate("[FansubA] Sample Show 2nd Season - 11 [1080p CR WEB-DL HEVC][MultiSub].mkv", true, 120, false, cfg)
	if good.Rejected || good.Score < 200 {
		t.Fatalf("expected high-scoring unrejected release, got %+v", good)
	}

	cam := Evaluate("Dexter Resurrection S02E06 480p CAM x264", false, 50, false, cfg)
	if !cam.Rejected || cam.Score >= 0 {
		t.Fatalf("expected CAM 480p rejected with negative score, got %+v", cam)
	}

	blk := Evaluate("[SubGroup] Frieren S2 - 11 (1080p).mkv", true, 500, true, cfg)
	if !blk.Rejected || blk.RejectReason != "Blocklisted" {
		t.Fatalf("expected blocklisted rejection, got %+v", blk)
	}
}

func TestEvaluateWithProfileAndMustContainRules(t *testing.T) {
	cfg := state.DefaultScoring()
	prof := &state.QualityProfile{
		ID:             "compact-hevc",
		MinSeeders:     1,
		MinScore:       0,
		ScoreOverrides: map[string]int{"cf-hevc": 80},
	}
	r := EvaluateWithRules("Show S01E01 1080p HEVC Dual-Audio", false, 20, false, cfg, prof, []string{"Dual-Audio"}, []string{"CAM"})
	if r.Rejected || r.Score < 180 {
		t.Fatalf("expected profile boost + must-contain pass, got %+v", r)
	}
	miss := EvaluateWithRules("Show S01E01 1080p HEVC", false, 20, false, cfg, prof, []string{"Dual-Audio"}, nil)
	if !miss.Rejected {
		t.Fatalf("expected rejection when must-contain missing: %+v", miss)
	}
	banned := EvaluateWithRules("Show S01E01 1080p Dual-Audio DubOnly", false, 20, false, cfg, prof, []string{"Dual-Audio"}, []string{"DubOnly"})
	if !banned.Rejected {
		t.Fatalf("expected rejection when must-not-contain hit: %+v", banned)
	}
}

func TestSandboxParsesTitle(t *testing.T) {
	cfg := state.DefaultScoring()
	sb := TestReleaseTitle("[FansubA] Sample Show 2nd Season - 11 [1080p CR WEB-DL].mkv", true, 50, cfg)
	if !sb.ParsedOK || sb.Season != 2 || sb.Episode != 11 || sb.Quality != "1080p" || sb.FlexgetReject != "" {
		t.Fatalf("unexpected sandbox output: %+v", sb)
	}
}
