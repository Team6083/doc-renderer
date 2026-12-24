package glyphs_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/team6083/doc-renderer/internal/glyphs"
	"github.com/team6083/doc-renderer/internal/testutil"
)

func TestBundledFonts(t *testing.T) {
	s := testutil.Glyphs(t)
	for _, r := range "王小明Aa0-，。「」\u3000#$\\<&\"堃喆𠮷" {
		if !s.Has(r) {
			t.Errorf("%q (%U) should be supported", r, r)
		}
	}
	for _, r := range []rune{'😀', '\u200b', '\uFFFD', '\uE000', '\t', -1, 0x110000} {
		if s.Has(r) {
			t.Errorf("%U should not be supported", r)
		}
	}
}

func TestLoadErrors(t *testing.T) {
	bad := filepath.Join(t.TempDir(), "bad.otf")
	if err := os.WriteFile(bad, []byte("not a font"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, paths := range [][]string{nil, {bad}, {bad + "x"}} {
		if _, err := glyphs.Load(paths...); err == nil {
			t.Errorf("Load(%v) succeeded", paths)
		}
	}
}
