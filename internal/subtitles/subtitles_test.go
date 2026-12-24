package subtitles

import "testing"

func TestNormalizeLang(t *testing.T) {
	cases := map[string]string{
		"":      "",
		"   ":   "",
		"en":    "en",
		"ENG":   "en",
		"eng":   "en",
		"en-US": "en",
		"rum":   "ro",
		"ron":   "ro",
		"ro":    "ro",
		"spa":   "es",
		"fre":   "fr",
		"fra":   "fr",
		"ger":   "de",
		"deu":   "de",
		"por":   "pt",
		"ita":   "it",
		"jpn":   "ja",
		"gre":   "gre",
	}
	for raw, want := range cases {
		if got := NormalizeLang(raw); got != want {
			t.Fatalf("NormalizeLang(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestNewRanksConfiguredLanguages(t *testing.T) {
	c := New("eng,spa")
	if got := c.langRank("eng"); got != 0 {
		t.Fatalf("eng rank = %d, want 0", got)
	}
	if got := c.langRank("es"); got != 1 {
		t.Fatalf("es rank = %d, want 1", got)
	}
	if got := c.langRank("fre"); got != 2 {
		t.Fatalf("unlisted language rank = %d, want 2 (last)", got)
	}

	multi := New("rum", "fre")
	if got := multi.langRank("ron"); got != 0 {
		t.Fatalf("ron rank = %d, want 0", got)
	}
	if got := multi.langRank("fra"); got != 1 {
		t.Fatalf("fra rank = %d, want 1", got)
	}

	defaults := New()
	if got := defaults.langRank("eng"); got != 0 {
		t.Fatalf("default eng rank = %d, want 0", got)
	}
	if got := defaults.langRank("rum"); got != 1 {
		t.Fatalf("default rum rank = %d, want 1 (not preferred)", got)
	}
	if got := New("").langRank("eng"); got != 0 {
		t.Fatalf("blank config should fall back to eng, rank = %d", got)
	}
}
