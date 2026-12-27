// Package testutil has helpers shared by the tests.
package testutil

import (
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/team6083/doc-renderer/internal/glyphs"
	"github.com/team6083/doc-renderer/internal/render"
	"github.com/team6083/doc-renderer/internal/template"
)

// RepoPath returns an absolute path inside the repository.
func RepoPath(elem ...string) string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(append([]string{filepath.Dir(file), "..", ".."}, elem...)...)
}

// Assets returns the assets downloaded by scripts/fetch-assets.sh. Tests fail
// without them instead of being skipped unnoticed.
func Assets(tb testing.TB) render.Assets {
	tb.Helper()
	dir := RepoPath(".assets")
	if _, err := os.Stat(filepath.Join(dir, "bin", "typst")); err != nil {
		tb.Fatalf("run scripts/fetch-assets.sh .assets first: %v", err)
	}
	return render.Assets{Dir: dir}
}

var loadGlyphs = sync.OnceValues(func() (*glyphs.Set, error) {
	return glyphs.Load(render.Assets{Dir: RepoPath(".assets")}.TextFonts()...)
})

// Glyphs returns the characters of the bundled fonts.
func Glyphs(tb testing.TB) *glyphs.Set {
	tb.Helper()
	Assets(tb)
	s, err := loadGlyphs()
	if err != nil {
		tb.Fatal(err)
	}
	return s
}

// ExampleTemplates is the directory of the example templates.
func ExampleTemplates() string { return RepoPath("examples", "templates") }

// Examples loads the example templates.
func Examples(tb testing.TB) *template.Catalog {
	tb.Helper()
	c, err := template.Load(ExampleTemplates(), Glyphs(tb), nil)
	if err != nil {
		tb.Fatal(err)
	}
	return c
}

// FakeTypst returns assets whose typst is the given shell script body.
func FakeTypst(tb testing.TB, script string) render.Assets {
	tb.Helper()
	dir := tb.TempDir()
	for _, d := range []string{"bin", "fonts", "packages"} {
		if err := os.Mkdir(filepath.Join(dir, d), 0o755); err != nil {
			tb.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "bin", "typst"), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		tb.Fatal(err)
	}
	return render.Assets{Dir: dir}
}
