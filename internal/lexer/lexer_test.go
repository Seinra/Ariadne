package lexer_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/Seinra/ariadne/internal/lexer"
)

func scanKinds(t *testing.T, src string) []lexer.Token {
	t.Helper()
	toks, err := lexer.Scan(src)
	if err != nil {
		t.Fatalf("Scan(%q) unexpected error: %v", src, err)
	}
	return toks
}

func kindsOf(toks []lexer.Token) []lexer.Kind {
	out := make([]lexer.Kind, 0, len(toks))
	for _, tok := range toks {
		out = append(out, tok.Kind)
	}
	return out
}

func TestScanKeywords(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want []lexer.Kind
	}{
		{name: "if keyword", src: "if", want: []lexer.Kind{lexer.If, lexer.EOF}},
		{name: "else keyword", src: "else", want: []lexer.Kind{lexer.Else, lexer.EOF}},
		{name: "for keyword", src: "for", want: []lexer.Kind{lexer.For, lexer.EOF}},
		{name: "keywords in sequence", src: "if else for", want: []lexer.Kind{lexer.If, lexer.Else, lexer.For, lexer.EOF}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := kindsOf(scanKinds(t, tc.src))
			if len(got) != len(tc.want) {
				t.Fatalf("kinds = %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("kinds[%d] = %v, want %v (all %v)", i, got[i], tc.want[i], got)
				}
			}
		})
	}
}

func TestScanIdentifiers(t *testing.T) {
	cases := []struct {
		name string
		src  string
		lits []string
	}{
		{name: "simple", src: "foo", lits: []string{"foo"}},
		{name: "underscore prefix", src: "_x", lits: []string{"_x"}},
		{name: "with digits", src: "foo123", lits: []string{"foo123"}},
		{name: "keyword prefix stays ident", src: "ifx", lits: []string{"ifx"}},
		{name: "keyword prefix else", src: "elsewhere", lits: []string{"elsewhere"}},
		{name: "for prefix", src: "format", lits: []string{"format"}},
		{name: "underscore only", src: "_", lits: []string{"_"}},
		{name: "upper", src: "Foo", lits: []string{"Foo"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			toks := scanKinds(t, tc.src)
			if len(toks) != len(tc.lits)+1 {
				t.Fatalf("Scan(%q) = %v, want %d ident tokens + EOF", tc.src, toks, len(tc.lits))
			}
			for i, want := range tc.lits {
				if toks[i].Kind != lexer.Ident {
					t.Fatalf("token[%d].Kind = %v, want Ident", i, toks[i].Kind)
				}
				if toks[i].Lit != want {
					t.Fatalf("token[%d].Lit = %q, want %q", i, toks[i].Lit, want)
				}
			}
			if toks[len(toks)-1].Kind != lexer.EOF {
				t.Fatalf("last token = %v, want EOF", toks[len(toks)-1].Kind)
			}
		})
	}
}

func TestScanIntLiterals(t *testing.T) {
	cases := []struct {
		name string
		src  string
		lit  string
	}{
		{name: "zero", src: "0", lit: "0"},
		{name: "multi digit", src: "42", lit: "42"},
		{name: "leading zeros kept raw", src: "007", lit: "007"},
		{name: "large", src: "1234567890", lit: "1234567890"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			toks := scanKinds(t, tc.src)
			if len(toks) != 2 {
				t.Fatalf("Scan(%q) = %v, want 1 int + EOF", tc.src, toks)
			}
			if toks[0].Kind != lexer.Int {
				t.Fatalf("Kind = %v, want Int", toks[0].Kind)
			}
			if toks[0].Lit != tc.lit {
				t.Fatalf("Lit = %q, want %q", toks[0].Lit, tc.lit)
			}
		})
	}
}

func TestScanStringLiterals(t *testing.T) {
	cases := []struct {
		name string
		src  string
		lit  string
	}{
		{name: "empty", src: `""`, lit: `""`},
		{name: "simple", src: `"hi"`, lit: `"hi"`},
		{name: "with spaces", src: `"hello world"`, lit: `"hello world"`},
		{name: "escape newline", src: `"a\nb"`, lit: `"a\nb"`},
		{name: "escape tab", src: `"a\tb"`, lit: `"a\tb"`},
		{name: "escape quote", src: `"a\"b"`, lit: `"a\"b"`},
		{name: "escape backslash", src: `"a\\b"`, lit: `"a\\b"`},
		{name: "escape carriage", src: `"a\rb"`, lit: `"a\rb"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			toks := scanKinds(t, tc.src)
			if len(toks) != 2 {
				t.Fatalf("Scan(%q) = %v, want 1 string + EOF", tc.src, toks)
			}
			if toks[0].Kind != lexer.String {
				t.Fatalf("Kind = %v, want String", toks[0].Kind)
			}
			if toks[0].Lit != tc.lit {
				t.Fatalf("Lit = %q, want %q", toks[0].Lit, tc.lit)
			}
		})
	}
}

func TestScanDelimiters(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want []lexer.Kind
	}{
		{name: "parens", src: "()", want: []lexer.Kind{lexer.LParen, lexer.RParen}},
		{name: "braces", src: "{}", want: []lexer.Kind{lexer.LBrace, lexer.RBrace}},
		{name: "brackets", src: "[]", want: []lexer.Kind{lexer.LBracket, lexer.RBracket}},
		{name: "comma", src: ",", want: []lexer.Kind{lexer.Comma}},
		{name: "semicolon", src: ";", want: []lexer.Kind{lexer.Semicolon}},
		{name: "colon", src: ":", want: []lexer.Kind{lexer.Colon}},
		{name: "dot", src: ".", want: []lexer.Kind{lexer.Dot}},
		{name: "assign", src: "=", want: []lexer.Kind{lexer.Assign}},
		{name: "eq", src: "==", want: []lexer.Kind{lexer.Eq}},
		{name: "not", src: "!", want: []lexer.Kind{lexer.Not}},
		{name: "noteq", src: "!=", want: []lexer.Kind{lexer.NotEq}},
		{name: "plus", src: "+", want: []lexer.Kind{lexer.Plus}},
		{name: "minus", src: "-", want: []lexer.Kind{lexer.Minus}},
		{name: "star", src: "*", want: []lexer.Kind{lexer.Star}},
		{name: "slash", src: "/", want: []lexer.Kind{lexer.Slash}},
		{name: "percent", src: "%", want: []lexer.Kind{lexer.Percent}},
		{name: "lt", src: "<", want: []lexer.Kind{lexer.Lt}},
		{name: "le", src: "<=", want: []lexer.Kind{lexer.Le}},
		{name: "gt", src: ">", want: []lexer.Kind{lexer.Gt}},
		{name: "ge", src: ">=", want: []lexer.Kind{lexer.Ge}},
		{name: "amp", src: "&", want: []lexer.Kind{lexer.Amp}},
		{name: "and", src: "&&", want: []lexer.Kind{lexer.And}},
		{name: "pipe", src: "|", want: []lexer.Kind{lexer.Pipe}},
		{name: "or", src: "||", want: []lexer.Kind{lexer.Or}},
		{name: "define", src: ":=", want: []lexer.Kind{lexer.Define}},
		{name: "call shape", src: "f(x, 1)", want: []lexer.Kind{lexer.Ident, lexer.LParen, lexer.Ident, lexer.Comma, lexer.Int, lexer.RParen}},
		{name: "block shape", src: "if x { y }", want: []lexer.Kind{lexer.If, lexer.Ident, lexer.LBrace, lexer.Ident, lexer.RBrace}},
		{name: "compare shape", src: "a == b", want: []lexer.Kind{lexer.Ident, lexer.Eq, lexer.Ident}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			toks := scanKinds(t, tc.src)
			// strip trailing EOF for comparison
			if len(toks) == 0 || toks[len(toks)-1].Kind != lexer.EOF {
				t.Fatalf("Scan(%q) missing trailing EOF: %v", tc.src, toks)
			}
			got := kindsOf(toks[:len(toks)-1])
			if len(got) != len(tc.want) {
				t.Fatalf("Scan(%q) kinds = %v, want %v", tc.src, got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("Scan(%q) kinds[%d] = %v, want %v (all %v)", tc.src, i, got[i], tc.want[i], got)
				}
			}
		})
	}
}

func TestByteSpans(t *testing.T) {
	toks := scanKinds(t, "if foo")
	if len(toks) != 3 {
		t.Fatalf("got %v", toks)
	}
	if toks[0].Span.Start != 0 || toks[0].Span.End != 2 {
		t.Fatalf("if span = %+v, want {0 2}", toks[0].Span)
	}
	if toks[1].Span.Start != 3 || toks[1].Span.End != 6 {
		t.Fatalf("foo span = %+v, want {3 6}", toks[1].Span)
	}
	if toks[1].Lit != "foo" {
		t.Fatalf("lit = %q, want foo", toks[1].Lit)
	}
	// spans stay byte-exact across skipped whitespace and comments
	toks = scanKinds(t, "if /*skip*/ foo")
	if len(toks) != 3 {
		t.Fatalf("comment-skipped tokens = %v", toks)
	}
	if toks[1].Lit != "foo" {
		t.Fatalf("lit after comment = %q, want foo", toks[1].Lit)
	}
	if toks[1].Span.Start != 12 || toks[1].Span.End != 15 {
		t.Fatalf("foo span across comment = %+v, want {12 15}", toks[1].Span)
	}
	// string span covers both quotes
	toks = scanKinds(t, `"hi"`)
	if toks[0].Span.Start != 0 || toks[0].Span.End != 4 {
		t.Fatalf("string span = %+v, want {0 4}", toks[0].Span)
	}
	// multi-char operator span
	toks = scanKinds(t, "a == b")
	if len(toks) != 4 {
		t.Fatalf("got %v", toks)
	}
	if toks[1].Span.Start != 2 || toks[1].Span.End != 4 {
		t.Fatalf("== span = %+v, want {2 4}", toks[1].Span)
	}
	// EOF span is zero-width at end of input
	if toks[3].Span.Start != len("a == b") || toks[3].Span.End != len("a == b") {
		t.Fatalf("EOF span = %+v, want {%d %d}", toks[3].Span, len("a == b"), len("a == b"))
	}
}

func TestCommentsSkippedWithSpanInfo(t *testing.T) {
	lx := lexer.New("if /* a */ else")
	var kinds []lexer.Kind
	for {
		tok, err := lx.Next()
		if err != nil {
			t.Fatalf("Next error: %v", err)
		}
		kinds = append(kinds, tok.Kind)
		if tok.Kind == lexer.EOF {
			break
		}
	}
	if len(kinds) != 3 || kinds[0] != lexer.If || kinds[1] != lexer.Else || kinds[2] != lexer.EOF {
		t.Fatalf("kinds across block comment = %v, want [If Else EOF]", kinds)
	}
	got := lx.Comments()
	if len(got) != 1 {
		t.Fatalf("comments = %+v, want 1 skipped comment", got)
	}
	if got[0].Span.Start != 3 || got[0].Span.End != 10 {
		t.Fatalf("block comment span = %+v, want {3 10}", got[0].Span)
	}
	if got[0].Text != "/* a */" {
		t.Fatalf("block comment text = %q, want %q", got[0].Text, "/* a */")
	}

	lx = lexer.New("if // tail\nelse")
	kinds = nil
	for {
		tok, err := lx.Next()
		if err != nil {
			t.Fatalf("Next error: %v", err)
		}
		kinds = append(kinds, tok.Kind)
		if tok.Kind == lexer.EOF {
			break
		}
	}
	if len(kinds) != 3 || kinds[0] != lexer.If || kinds[1] != lexer.Else {
		t.Fatalf("kinds across line comment = %v", kinds)
	}
	got = lx.Comments()
	if len(got) != 1 {
		t.Fatalf("line comments = %+v, want 1", got)
	}
	if got[0].Text != "// tail" {
		t.Fatalf("line comment text = %q", got[0].Text)
	}
	if got[0].Span.Start != 3 || got[0].Span.End != 10 {
		t.Fatalf("line comment span = %+v, want {3 10}", got[0].Span)
	}
}

func TestLexerErrorsCarryPosition(t *testing.T) {
	cases := []struct {
		name       string
		src        string
		wantOffset int
		wantLine   int
		wantCol    int
	}{
		{name: "dollar", src: "if $", wantOffset: 3, wantLine: 1, wantCol: 4},
		{name: "at", src: "@", wantOffset: 0, wantLine: 1, wantCol: 1},
		{name: "hash", src: "#", wantOffset: 0, wantLine: 1, wantCol: 1},
		{name: "backslash", src: "\\", wantOffset: 0, wantLine: 1, wantCol: 1},
		{name: "single quote forbidden", src: "'a'", wantOffset: 0, wantLine: 1, wantCol: 1},
		{name: "backtick forbidden", src: "`x`", wantOffset: 0, wantLine: 1, wantCol: 1},
		{name: "question forbidden", src: "?", wantOffset: 0, wantLine: 1, wantCol: 1},
		{name: "second line position", src: "if\n$", wantOffset: 3, wantLine: 2, wantCol: 1},
		{name: "column after ident", src: "ab $", wantOffset: 3, wantLine: 1, wantCol: 4},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := lexer.Scan(tc.src)
			if err == nil {
				t.Fatalf("Scan(%q) = nil error, want lexer error", tc.src)
			}
			var lerr *lexer.Error
			if !errors.As(err, &lerr) {
				t.Fatalf("Scan(%q) error type = %T, want *lexer.Error", tc.src, err)
			}
			if lerr.Pos.Offset != tc.wantOffset {
				t.Fatalf("offset = %d, want %d (%v)", lerr.Pos.Offset, tc.wantOffset, lerr)
			}
			if lerr.Pos.Line != tc.wantLine {
				t.Fatalf("line = %d, want %d (%v)", lerr.Pos.Line, tc.wantLine, lerr)
			}
			if lerr.Pos.Column != tc.wantCol {
				t.Fatalf("column = %d, want %d (%v)", lerr.Pos.Column, tc.wantCol, lerr)
			}
			if lerr.Span.Start != tc.wantOffset {
				t.Fatalf("error span start = %d, want %d", lerr.Span.Start, tc.wantOffset)
			}
		})
	}
}

func TestLexerTerminatedInputErrors(t *testing.T) {
	for _, src := range []string{`"abc`, `"abc\\`, "/* abc", "/* abc *", `"bad \q escape"`} {
		t.Run(src, func(t *testing.T) {
			_, err := lexer.Scan(src)
			if err == nil {
				t.Fatalf("Scan(%q) = nil, want unterminated/invalid error", src)
			}
			var lerr *lexer.Error
			if !errors.As(err, &lerr) {
				t.Fatalf("error type = %T, want *lexer.Error", err)
			}
		})
	}
}

func TestScanEmptyAndEOF(t *testing.T) {
	toks := scanKinds(t, "")
	if len(toks) != 1 || toks[0].Kind != lexer.EOF {
		t.Fatalf("empty scan = %v, want [EOF]", toks)
	}
	toks = scanKinds(t, "   \t\n  ")
	if len(toks) != 1 || toks[0].Kind != lexer.EOF {
		t.Fatalf("whitespace scan = %v, want [EOF]", toks)
	}
}

func TestNextStreamsTokens(t *testing.T) {
	lx := lexer.New("for i { }")
	var got []lexer.Kind
	for {
		tok, err := lx.Next()
		if err != nil {
			t.Fatalf("Next: %v", err)
		}
		got = append(got, tok.Kind)
		if tok.Kind == lexer.EOF {
			break
		}
	}
	want := []lexer.Kind{lexer.For, lexer.Ident, lexer.LBrace, lexer.RBrace, lexer.EOF}
	if len(got) != len(want) {
		t.Fatalf("stream = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("stream[%d] = %v, want %v", i, got[i], want[i])
		}
	}
}

func TestKindStringCoversCore(t *testing.T) {
	for _, k := range []lexer.Kind{lexer.EOF, lexer.Ident, lexer.Int, lexer.String, lexer.If, lexer.Else, lexer.For} {
		if k.String() == "" || k.String() == "unknown" {
			t.Fatalf("Kind(%d).String() = %q, want name", int(k), k.String())
		}
	}
}

func TestScanLongestMatchPrefix(t *testing.T) {
	toks := scanKinds(t, "a===b")
	want := []lexer.Kind{lexer.Ident, lexer.Eq, lexer.Assign, lexer.Ident, lexer.EOF}
	got := kindsOf(toks)
	if len(got) != len(want) {
		t.Fatalf("a===b kinds = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("a===b kinds[%d] = %v, want %v", i, got[i], want[i])
		}
	}
	if toks[1].Span.Start != 1 || toks[1].Span.End != 3 {
		t.Fatalf("== span = %+v, want {1 3}", toks[1].Span)
	}
	toks = scanKinds(t, "a:=b")
	want = []lexer.Kind{lexer.Ident, lexer.Define, lexer.Ident, lexer.EOF}
	got = kindsOf(toks)
	if len(got) != len(want) {
		t.Fatalf("a:=b kinds = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("a:=b kinds[%d] = %v, want %v", i, got[i], want[i])
		}
	}
}

func TestLexerErrorSpanEndBumps(t *testing.T) {
	_, err := lexer.Scan("if $")
	if err == nil {
		t.Fatal("Scan(if $) = nil, want error")
	}
	var lerr *lexer.Error
	if !errors.As(err, &lerr) {
		t.Fatalf("error type = %T, want *lexer.Error", err)
	}
	// single-byte failure: zero-width span at the failure point
	if lerr.Span.Start != 3 || lerr.Span.End != 3 {
		t.Fatalf("error span = %+v, want {3 3}", lerr.Span)
	}
	_, err = lexer.Scan("/* abc")
	if err == nil {
		t.Fatal("Scan(/* abc) = nil, want unterminated error")
	}
	if !errors.As(err, &lerr) {
		t.Fatalf("error type = %T, want *lexer.Error", err)
	}
	// unterminated block comment points at the opener
	if lerr.Pos != (lexer.Pos{Offset: 0, Line: 1, Column: 1}) {
		t.Fatalf("pos = %+v, want {0 1 1}", lerr.Pos)
	}
	if lerr.Span.Start != 0 {
		t.Fatalf("error span start = %d, want 0", lerr.Span.Start)
	}
}

func TestCommentsCRLF(t *testing.T) {
	lx := lexer.New("if // t\r\nelse")
	var got []lexer.Kind
	for {
		tok, err := lx.Next()
		if err != nil {
			t.Fatalf("Next error: %v", err)
		}
		got = append(got, tok.Kind)
		if tok.Kind == lexer.EOF {
			break
		}
	}
	want := []lexer.Kind{lexer.If, lexer.Else, lexer.EOF}
	if len(got) != len(want) {
		t.Fatalf("kinds across CRLF comment = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("kinds[%d] = %v, want %v", i, got[i], want[i])
		}
	}
	comments := lx.Comments()
	if len(comments) != 1 {
		t.Fatalf("comments = %+v, want 1", comments)
	}
	if comments[0].Text != "// t" {
		t.Fatalf("comment text = %q, want %q", comments[0].Text, "// t")
	}
}

func TestBlockCommentLoneCRBumpsLine(t *testing.T) {
	// R3-001: lone CR inside a block comment must bump Line like outside.
	// Line is observed through the Pos of the first error after the comment.
	_, err := lexer.Scan("/* a\rb */ $")
	if err == nil {
		t.Fatal("Scan = nil, want error after comment")
	}
	var lerr *lexer.Error
	if !errors.As(err, &lerr) {
		t.Fatalf("error type = %T, want *lexer.Error", err)
	}
	want := lexer.Pos{Offset: 10, Line: 2, Column: 6}
	if lerr.Pos != want {
		t.Fatalf("pos = %+v, want %+v", lerr.Pos, want)
	}
	if lerr.Span.Start != 10 {
		t.Fatalf("error span start = %d, want 10", lerr.Span.Start)
	}
}

func TestScanRejectsNonASCII(t *testing.T) {
	// R3-002: non-ASCII bytes are forbidden at Scan level.
	for _, src := range []string{"α", "aα", "if α"} {
		t.Run(src, func(t *testing.T) {
			_, err := lexer.Scan(src)
			if err == nil {
				t.Fatalf("Scan(%q) = nil, want non-ASCII error", src)
			}
			var lerr *lexer.Error
			if !errors.As(err, &lerr) {
				t.Fatalf("error type = %T, want *lexer.Error", err)
			}
		})
	}
}

func TestScanStringEmbeddedLineBreak(t *testing.T) {
	// R3-003: raw line breaks inside strings are unterminated-string errors.
	for _, src := range []string{"\"a\nb\"", "\"a\rb\""} {
		t.Run(fmt.Sprintf("%q", src), func(t *testing.T) {
			_, err := lexer.Scan(src)
			if err == nil {
				t.Fatalf("Scan(%q) = nil, want unterminated string error", src)
			}
			var lerr *lexer.Error
			if !errors.As(err, &lerr) {
				t.Fatalf("error type = %T, want *lexer.Error", err)
			}
		})
	}
}

func TestKindStringCoversDelimiters(t *testing.T) {
	// R3-004: every delimiter/operator Kind has a diagnostic name.
	cases := map[lexer.Kind]string{
		lexer.LParen: "(", lexer.RParen: ")",
		lexer.LBrace: "{", lexer.RBrace: "}",
		lexer.LBracket: "[", lexer.RBracket: "]",
		lexer.Comma: ",", lexer.Semicolon: ";", lexer.Colon: ":", lexer.Dot: ".",
		lexer.Assign: "=", lexer.Eq: "==",
		lexer.Not: "!", lexer.NotEq: "!=",
		lexer.Plus: "+", lexer.Minus: "-", lexer.Star: "*", lexer.Slash: "/", lexer.Percent: "%",
		lexer.Lt: "<", lexer.Le: "<=", lexer.Gt: ">", lexer.Ge: ">=",
		lexer.Amp: "&", lexer.And: "&&",
		lexer.Pipe: "|", lexer.Or: "||",
		lexer.Define: ":=",
	}
	for kind, want := range cases {
		if kind.String() != want {
			t.Fatalf("Kind(%d).String() = %q, want %q", int(kind), kind.String(), want)
		}
	}
}

func TestScanReservedKeywords(t *testing.T) {
	// T2: true/false/nil are reserved keywords, never Ident.
	cases := []struct {
		name string
		src  string
		want []lexer.Kind
	}{
		{name: "true keyword", src: "true", want: []lexer.Kind{lexer.True, lexer.EOF}},
		{name: "false keyword", src: "false", want: []lexer.Kind{lexer.False, lexer.EOF}},
		{name: "nil keyword", src: "nil", want: []lexer.Kind{lexer.Nil, lexer.EOF}},
		{name: "reserved in sequence", src: "true false nil", want: []lexer.Kind{lexer.True, lexer.False, lexer.Nil, lexer.EOF}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := kindsOf(scanKinds(t, tc.src))
			if len(got) != len(tc.want) {
				t.Fatalf("kinds = %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("kinds[%d] = %v, want %v (all %v)", i, got[i], tc.want[i], got)
				}
			}
		})
	}
}

func TestReservedKeywordsNotIdent(t *testing.T) {
	// T2: reserved words must not lex as Ident; prefixes still do.
	for _, src := range []string{"true", "false", "nil"} {
		toks := scanKinds(t, src)
		if toks[0].Kind == lexer.Ident {
			t.Fatalf("Scan(%q) Kind = Ident, want reserved keyword", src)
		}
		if toks[0].Lit != src {
			t.Fatalf("Scan(%q) Lit = %q, want %q", src, toks[0].Lit, src)
		}
	}
	for _, src := range []string{"truex", "falsey", "nilx", "atrue"} {
		toks := scanKinds(t, src)
		if toks[0].Kind != lexer.Ident {
			t.Fatalf("Scan(%q) Kind = %v, want Ident", src, toks[0].Kind)
		}
	}
}

func TestKindStringCoversReserved(t *testing.T) {
	// T2: new keyword Kinds have diagnostic names.
	cases := map[lexer.Kind]string{
		lexer.True: "true", lexer.False: "false", lexer.Nil: "nil",
	}
	for kind, want := range cases {
		if kind.String() != want {
			t.Fatalf("Kind(%d).String() = %q, want %q", int(kind), kind.String(), want)
		}
	}
}

func TestScanRejectsNonDecimalNumbers(t *testing.T) {
	// T2: decimal-only ints; hex, float, rune literals are positioned errors.
	cases := []struct {
		name       string
		src        string
		wantOffset int
		wantLine   int
		wantCol    int
	}{
		{name: "hex lower", src: "0x1F", wantOffset: 0, wantLine: 1, wantCol: 1},
		{name: "hex upper", src: "0X1F", wantOffset: 0, wantLine: 1, wantCol: 1},
		{name: "hex after ident", src: "x 0x", wantOffset: 2, wantLine: 1, wantCol: 3},
		{name: "float dot", src: "1.5", wantOffset: 0, wantLine: 1, wantCol: 1},
		{name: "float exponent", src: "1e3", wantOffset: 0, wantLine: 1, wantCol: 1},
		{name: "float exponent upper", src: "1E3", wantOffset: 0, wantLine: 1, wantCol: 1},
		{name: "float second line", src: "x\n1.5", wantOffset: 2, wantLine: 2, wantCol: 1},
		{name: "rune literal", src: "'a'", wantOffset: 0, wantLine: 1, wantCol: 1},
		{name: "rune after ident", src: "x 'a'", wantOffset: 2, wantLine: 1, wantCol: 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := lexer.Scan(tc.src)
			if err == nil {
				t.Fatalf("Scan(%q) = nil error, want positioned lexer error", tc.src)
			}
			var lerr *lexer.Error
			if !errors.As(err, &lerr) {
				t.Fatalf("Scan(%q) error type = %T, want *lexer.Error", tc.src, err)
			}
			if lerr.Pos.Offset != tc.wantOffset {
				t.Fatalf("offset = %d, want %d (%v)", lerr.Pos.Offset, tc.wantOffset, lerr)
			}
			if lerr.Pos.Line != tc.wantLine {
				t.Fatalf("line = %d, want %d (%v)", lerr.Pos.Line, tc.wantLine, lerr)
			}
			if lerr.Pos.Column != tc.wantCol {
				t.Fatalf("column = %d, want %d (%v)", lerr.Pos.Column, tc.wantCol, lerr)
			}
			if lerr.Span.Start != tc.wantOffset {
				t.Fatalf("error span start = %d, want %d", lerr.Span.Start, tc.wantOffset)
			}
		})
	}
}

func TestScanStringInvalidEscapes(t *testing.T) {
	// T2: \\0 \\x \\u are invalid; valid set stays exactly n t r " \\.
	for _, src := range []string{`"a\0b"`, `"a\x41b"`, `"a\u0041b"`, `"\q"`} {
		t.Run(src, func(t *testing.T) {
			_, err := lexer.Scan(src)
			if err == nil {
				t.Fatalf("Scan(%q) = nil, want invalid-escape error", src)
			}
			var lerr *lexer.Error
			if !errors.As(err, &lerr) {
				t.Fatalf("error type = %T, want *lexer.Error", err)
			}
			if lerr.Pos.Offset != 0 || lerr.Pos.Line != 1 || lerr.Pos.Column != 1 {
				t.Fatalf("pos = %+v, want {0 1 1}", lerr.Pos)
			}
			if lerr.Span.Start != 0 {
				t.Fatalf("error span start = %d, want 0", lerr.Span.Start)
			}
		})
	}
}

func TestScanReservedHostileSurface(t *testing.T) {
	// T4: hostile surface is ONE Reserved Kind, never Ident.
	words := []string{"func", "import", "package", "go", "defer", "chan", "load", "def", "lambda", "spawn", "race", "cancel", "await", "yield", "class", "global", "nonlocal", "async"}
	for _, w := range words {
		t.Run(w, func(t *testing.T) {
			toks := scanKinds(t, w)
			if len(toks) != 2 {
				t.Fatalf("Scan(%q) = %v, want 1 reserved + EOF", w, toks)
			}
			if toks[0].Kind != lexer.Reserved {
				t.Fatalf("Scan(%q) Kind = %v, want Reserved", w, toks[0].Kind)
			}
			if toks[0].Lit != w {
				t.Fatalf("Scan(%q) Lit = %q, want %q", w, toks[0].Lit, w)
			}
			if toks[0].Span.Start != 0 || toks[0].Span.End != len(w) {
				t.Fatalf("Scan(%q) span = %+v, want {0 %d}", w, toks[0].Span, len(w))
			}
			if toks[1].Kind != lexer.EOF {
				t.Fatalf("trailing token = %v, want EOF", toks[1].Kind)
			}
		})
	}
}

func TestKindStringReserved(t *testing.T) {
	// T4: Reserved Kind has a diagnostic name (never "unknown"/"").
	if lexer.Reserved.String() == "" || lexer.Reserved.String() == "unknown" {
		t.Fatalf("Reserved.String() = %q, want diagnostic name", lexer.Reserved.String())
	}
	if lexer.Reserved.String() != "reserved" {
		t.Fatalf("Reserved.String() = %q, want %q", lexer.Reserved.String(), "reserved")
	}
}

func TestInStaysIdent(t *testing.T) {
	// T4: `in` is a contextual match, never Reserved.
	toks := scanKinds(t, "in")
	if toks[0].Kind != lexer.Ident {
		t.Fatalf("Scan(in) Kind = %v, want Ident", toks[0].Kind)
	}
	if toks[0].Lit != "in" {
		t.Fatalf("Scan(in) Lit = %q, want in", toks[0].Lit)
	}
	toks = scanKinds(t, "inside")
	if toks[0].Kind != lexer.Ident || toks[0].Lit != "inside" {
		t.Fatalf("Scan(inside) = %+v, want Ident inside", toks[0])
	}
}
