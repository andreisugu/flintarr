package webdav

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDefaultPrefix(t *testing.T) {
	c := New("https://router.example/dav", "user", "pass", "")
	if got := c.Prefix(); got != "/media/" {
		t.Fatalf("empty prefix => %q, want %q", got, "/media/")
	}
	for _, raw := range []string{"/", "", "   ", "/media"} {
		if got := New("https://router.example/dav", "", "", raw).Prefix(); got != "/media/" {
			t.Fatalf("prefix %q => %q, want %q", raw, got, "/media/")
		}
	}
	var nilClient *Client
	if got := nilClient.Prefix(); got != "/media/" {
		t.Fatalf("nil client => %q, want %q", got, "/media/")
	}
	if got := (&Client{}).Prefix(); got != "/media/" {
		t.Fatalf("zero client => %q, want %q", got, "/media/")
	}

	ok, err := c.sanitizeRelPath("/mnt/media/Shows/Dexter - Resurrection/Season 02/ep.mkv")
	if err != nil || ok != "/media/Shows/Dexter - Resurrection/Season 02/ep.mkv" {
		t.Fatalf("valid default-prefix path failed: ok=%q err=%v", ok, err)
	}
}

func TestCustomPrefix(t *testing.T) {
	cases := map[string]string{
		"/library":        "/library/",
		"/library/":       "/library/",
		"library":         "/library/",
		"/nas/media/sub/": "/nas/media/sub/",
	}
	for raw, want := range cases {
		if got := New("https://router.example/dav", "", "", raw).Prefix(); got != want {
			t.Fatalf("prefix %q => %q, want %q", raw, got, want)
		}
	}

	c := New("https://router.example/dav", "", "", "/library/")
	ok, err := c.sanitizeRelPath("/library/Shows/Dexter/Season 02/ep.mkv")
	if err != nil || ok != "/library/Shows/Dexter/Season 02/ep.mkv" {
		t.Fatalf("valid custom-prefix path failed: ok=%q err=%v", ok, err)
	}
	if _, err := c.sanitizeRelPath("/media/Shows/Dexter/Season 02/ep.mkv"); err == nil {
		t.Fatalf("path under the old /media/ prefix must be rejected for a /library/ client")
	}
}

func TestSanitizeRelPathRejectsTraversal(t *testing.T) {
	c := New("https://router.example/dav", "", "", "")
	for _, bad := range []string{
		"/etc/passwd",
		"/media/../../etc/shadow",
		"/etc/.transmission/settings.json",
		"/media/Shows/../../../etc/shadow",
	} {
		if _, err := c.sanitizeRelPath(bad); err == nil {
			t.Fatalf("expected %q to be rejected", bad)
		}
	}

	lib := New("https://router.example/dav", "", "", "/library/")
	for _, bad := range []string{"/library/../../etc/shadow", "/etc/shadow", "/media/Shows/x"} {
		if _, err := lib.sanitizeRelPath(bad); err == nil {
			t.Fatalf("expected %q to be rejected for a /library/ client", bad)
		}
	}
}

func TestDeleteRefusesHighLevelDirectory(t *testing.T) {
	c := New("https://router.example/dav", "", "", "/library/")
	for _, top := range []string{"/library/Anime", "/library/Shows", "/library/Movies", "/library/Shows/Dexter"} {
		err := c.Delete(context.Background(), top)
		if err == nil || !strings.Contains(err.Error(), "refusing to delete") {
			t.Fatalf("Delete(%q) => %v, want refusal", top, err)
		}
	}
}

func TestDeleteFolderAllowsItemDirRefusesTopLevel(t *testing.T) {
	var deleted string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		deleted = r.Method + " " + r.URL.Path
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	c := New(srv.URL, "", "", "/library/")
	for _, top := range []string{"/library/", "/library/Anime", "/library/Shows", "/library/Movies"} {
		err := c.DeleteFolder(context.Background(), top)
		if err == nil {
			t.Fatalf("DeleteFolder(%q) succeeded, want refusal", top)
		}
	}
	if err := c.DeleteFolder(context.Background(), "/library/Movies/Inception (2010)"); err != nil {
		t.Fatalf("DeleteFolder item dir failed: %v", err)
	}
	if deleted != "DELETE /library/Movies/Inception (2010)" {
		t.Fatalf("unexpected WebDAV request: %q", deleted)
	}
}
