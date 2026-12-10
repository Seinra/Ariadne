package parser_test

import (
	"testing"

	"github.com/Seinra/ariadne/internal/lexer"
	"github.com/Seinra/ariadne/internal/parser"
)

// T15 RED: Program retains the source text it was parsed from, so
// downstream passes (Check, Run) resolve positions against the
// parsed source — never another string.
func TestProgramRetainsSource(t *testing.T) {
	for _, src := range []string{`{ 1 }`, "{\nfor x in 2 { x }\n}", ""} {
		prog := mustParse(t, src)
		if prog.Source != src {
			t.Fatalf("Parse(%q).Source = %q, want the parsed source", src, prog.Source)
		}
	}
}

func TestParseTokensRetainsPassedSource(t *testing.T) {
	tokens, err := lexer.Scan("{ 1 }")
	if err != nil {
		t.Fatalf("Scan unexpected error: %v", err)
	}
	const src = "{ 1 }"
	prog, err := parser.ParseTokens(tokens, src)
	if err != nil {
		t.Fatalf("ParseTokens unexpected error: %v", err)
	}
	if prog.Source != src {
		t.Fatalf("ParseTokens.Source = %q, want %q", prog.Source, src)
	}
}

func TestParseErrorResolvesAgainstParsedSource(t *testing.T) {
	// The parser already reports real lines; this pins that the
	// resolver and the error agree on the parsed text: the bad `if`
	// sits on line 2 of the parsed source.
	perr := mustParseError(t, "{\nif {")
	if perr.Pos.Line != 2 {
		t.Fatalf("pos = %+v, want line 2 of the parsed source", perr.Pos)
	}
}
