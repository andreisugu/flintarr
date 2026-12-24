package scoring

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/andreisugu/flintarr/internal/scanner"
	"github.com/andreisugu/flintarr/internal/state"
)

type Result struct {
	Score        int      `json:"score"`
	Matched      []string `json:"matched,omitempty"`
	Rejected     bool     `json:"rejected"`
	RejectReason string   `json:"reject_reason,omitempty"`
}

type SandboxResult struct {
	Title          string   `json:"title"`
	Season         int      `json:"season"`
	Episode        int      `json:"episode"`
	ParsedOK       bool     `json:"parsed_ok"`
	Quality        string   `json:"quality"`
	Score          int      `json:"score"`
	MatchedFormats []string `json:"matched_formats,omitempty"`
	Rejected       bool     `json:"rejected"`
	RejectReason   string   `json:"reject_reason,omitempty"`
	FlexgetReject  string   `json:"flexget_reject,omitempty"`
}

var flexgetRejectPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\bBatch\b`),
	regexp.MustCompile(`(?i)\bComplete\b`),
	regexp.MustCompile(`(?i)\bBD\b`),
	regexp.MustCompile(`(?i)\bBlu-?Ray\b`),
	regexp.MustCompile(`(?i)\bRAW\b`),
	regexp.MustCompile(`(?i)\b480p\b`),
	regexp.MustCompile(`(?i)\bCAM\b`),
	regexp.MustCompile(`(?i)\bTS\b`),
	regexp.MustCompile(`(?i)\b(VOSTFR|FRENCH|ESP|Castellano|BIG5)\b`),
}

func ValidateFormats(formats []state.CustomFormat) error {
	for _, f := range formats {
		pat := strings.TrimSpace(f.Pattern)
		if pat == "" {
			return fmt.Errorf("custom format %q has empty pattern", f.Name)
		}
		if strings.EqualFold(pat, "TRUSTED") {
			continue
		}
		if _, err := regexp.Compile(pat); err != nil {
			return fmt.Errorf("custom format %q invalid regex: %w", f.Name, err)
		}
	}
	return nil
}

func Evaluate(title string, trusted bool, seeders int, blocked bool, cfg state.ScoringConfig) Result {
	return EvaluateWithRules(title, trusted, seeders, blocked, cfg, nil, nil, nil)
}

func matchAnyTerm(title string, terms []string) (string, bool) {
	for _, raw := range terms {
		t := strings.TrimSpace(raw)
		if t == "" {
			continue
		}
		if re, err := regexp.Compile("(?i)" + t); err == nil {
			if re.MatchString(title) {
				return t, true
			}
		} else if strings.Contains(strings.ToLower(title), strings.ToLower(t)) {
			return t, true
		}
	}
	return "", false
}

func EvaluateWithRules(
	title string,
	trusted bool,
	seeders int,
	blocked bool,
	cfg state.ScoringConfig,
	profile *state.QualityProfile,
	mustContain []string,
	mustNotContain []string,
) Result {
	res := Result{}
	minSeeds := cfg.MinSeeders
	minScore := cfg.MinScore
	var overrides map[string]int
	var allMust, allMustNot []string

	if profile != nil {
		minSeeds = profile.MinSeeders
		minScore = profile.MinScore
		overrides = profile.ScoreOverrides
		allMust = append(allMust, profile.MustContain...)
		allMustNot = append(allMustNot, profile.MustNotContain...)
	}
	allMust = append(allMust, mustContain...)
	allMustNot = append(allMustNot, mustNotContain...)

	for _, f := range cfg.Formats {
		if !f.Enabled || strings.TrimSpace(f.Pattern) == "" {
			continue
		}
		matched := false
		if strings.EqualFold(strings.TrimSpace(f.Pattern), "TRUSTED") {
			matched = trusted
		} else if re, err := regexp.Compile(f.Pattern); err == nil {
			matched = re.MatchString(title)
		}
		if matched {
			sc := f.Score
			if overrides != nil {
				if ov, ok := overrides[f.ID]; ok {
					sc = ov
				}
			}
			res.Score += sc
			res.Matched = append(res.Matched, fmt.Sprintf("%s (%+d)", f.Name, sc))
		}
	}

	// Enforce Must-Not-Contain
	if term, hit := matchAnyTerm(title, allMustNot); hit {
		res.Rejected = true
		res.RejectReason = fmt.Sprintf("Must-not-contain matched: %s", term)
		return res
	}
	// Enforce Must-Contain (at least one required term if list non-empty)
	if len(allMust) > 0 {
		if _, hit := matchAnyTerm(title, allMust); !hit {
			res.Rejected = true
			res.RejectReason = "Missing required must-contain term"
			return res
		}
	}

	switch {
	case blocked:
		res.Rejected = true
		res.RejectReason = "Blocklisted"
	case minSeeds > 0 && seeders < minSeeds:
		res.Rejected = true
		res.RejectReason = fmt.Sprintf("Seeders %d < min %d", seeders, minSeeds)
	case res.Score < minScore:
		res.Rejected = true
		res.RejectReason = fmt.Sprintf("Score %d < min %d", res.Score, minScore)
	}
	return res
}

func TestReleaseTitle(title string, trusted bool, seeders int, cfg state.ScoringConfig) SandboxResult {
	s, e, q, ok := scanner.ParseEpisodeFilename(title, 1)
	ev := Evaluate(title, trusted, seeders, false, cfg)
	fgRej := ""
	for _, re := range flexgetRejectPatterns {
		if re.MatchString(title) {
			fgRej = "Rejected by FlexGet regex: " + re.String()
			break
		}
	}
	return SandboxResult{
		Title:          title,
		Season:         s,
		Episode:        e,
		ParsedOK:       ok,
		Quality:        q,
		Score:          ev.Score,
		MatchedFormats: ev.Matched,
		Rejected:       ev.Rejected,
		RejectReason:   ev.RejectReason,
		FlexgetReject:  fgRej,
	}
}
