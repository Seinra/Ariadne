package lexer_test

import (
	"testing"

	"github.com/Seinra/ariadne/internal/lexer"
)

// T17 R1 RED: single-quotes lex as String with the same pinned escapes.
func TestScanSingleQuotesLexAsString(t *testing.T) {
	for _, src := range []string{`'a'`, `'a\nb'`, `'say "hi"'`, `'it\'s'`, `'a\\b'`} {
		toks, err := lexer.Scan(src)
		if err != nil {
			t.Fatalf("Scan(%q): %v, want String token", src, err)
		}
		if len(toks) != 2 || toks[0].Kind != lexer.String {
			t.Fatalf("Scan(%q) kinds = %v, want [String EOF]", src, toks)
		}
	}
}

func TestScanSingleQuotesUnterminatedFails(t *testing.T) {
	for _, src := range []string{`'abc`, "'abc\\", "'a\nb'"} {
		if _, err := lexer.Scan(src); err == nil {
			t.Fatalf("Scan(%q): expected error, got nil", src)
		}
	}
}

// T17 triangulate: `def` is the Def keyword (not Ident, not Reserved);
// both quote styles share the escape set; invalid escapes refuse in both.
func TestSurfaceDefKeyword(t *testing.T) {
	toks, err := lexer.Scan(`def f(a) { a }`)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if toks[0].Kind != lexer.Def {
		t.Fatalf("toks[0] = %v, want Def", toks[0].Kind)
	}
	if lexer.Def.String() != "def" {
		t.Fatalf("Def.String() = %q, want def", lexer.Def.String())
	}
}

func TestSurfaceSingleQuoteEscapes(t *testing.T) {
	for _, src := range []string{`'a'`, `'\"'`, `"'"`, `'it\'s'`, `"say \"hi\""`, `'a\nb\tc\rd\\e'`} {
		toks, err := lexer.Scan(src)
		if err != nil {
			t.Fatalf("Scan(%q): %v", src, err)
		}
		if toks[0].Kind != lexer.String {
			t.Fatalf("Scan(%q) kind = %v, want String", src, toks[0].Kind)
		}
	}
	for _, src := range []string{`'\q'`, `"\q"`, `'a\0b'`, `"a\xb"`} {
		if _, err := lexer.Scan(src); err == nil {
			t.Fatalf("Scan(%q) = nil, want invalid-escape error", src)
		}
	}
}
