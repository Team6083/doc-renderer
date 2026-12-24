// Package glyphs answers which characters the bundled fonts can print. Typst
// reports a missing glyph neither as an error nor as a warning, so the service
// has to check input itself.
package glyphs

import (
	"fmt"
	"os"
	"unicode/utf8"

	"golang.org/x/image/font/sfnt"
)

const maxRunes = utf8.MaxRune + 1

// Set is a set of characters.
type Set struct {
	bits [maxRunes/64 + 1]uint64
}

// Has reports whether r is in the set.
func (s *Set) Has(r rune) bool {
	return r >= 0 && r < maxRunes && s.bits[r/64]&(1<<(uint(r)%64)) != 0
}

// Load returns the characters that every one of the given font files has a
// glyph for.
func Load(paths ...string) (*Set, error) {
	if len(paths) == 0 {
		return nil, fmt.Errorf("no fonts given")
	}
	out := &Set{}
	for i, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		f, err := sfnt.Parse(raw)
		if err != nil {
			return nil, fmt.Errorf("parse font %s: %w", p, err)
		}
		var buf sfnt.Buffer
		cur := &Set{}
		for r := rune(0); r < maxRunes; r++ {
			g, err := f.GlyphIndex(&buf, r)
			if err != nil {
				return nil, fmt.Errorf("read font %s: %w", p, err)
			}
			if g != 0 {
				cur.bits[r/64] |= 1 << (uint(r) % 64)
			}
		}
		for j := range out.bits {
			if i == 0 {
				out.bits[j] = cur.bits[j]
			} else {
				out.bits[j] &= cur.bits[j]
			}
		}
	}
	return out, nil
}
