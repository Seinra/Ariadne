package lexer_test

import (
	"testing"

	"github.com/Seinra/ariadne/internal/lexer"
)

// T15 RED: shared line table + resolver next to lexer.Span. Column
// counts bytes from the line start (same contract as strings: bytes,
// never runes), 1-based like Line. Newline accounting mirrors the
// scanner: CRLF collapses to one break, lone CR breaks too.
func TestLineTableResolve(t *testing.T) {
	src := "ab\ncde\n\nf"
	table := lexer.NewLineTable(src)
	cases := []struct {
		name   string
		offset int
		want   lexer.Pos
	}{
		{name: "first byte", offset: 0, want: lexer.Pos{Offset: 0, Line: 1, Column: 1}},
		{name: "same line", offset: 1, want: lexer.Pos{Offset: 1, Line: 1, Column: 2}},
		{name: "newline byte belongs to line 1", offset: 2, want: lexer.Pos{Offset: 2, Line: 1, Column: 3}},
		{name: "second line start", offset: 3, want: lexer.Pos{Offset: 3, Line: 2, Column: 1}},
		{name: "second line mid", offset: 5, want: lexer.Pos{Offset: 5, Line: 2, Column: 3}},
		{name: "empty third line", offset: 7, want: lexer.Pos{Offset: 7, Line: 3, Column: 1}},
		{name: "fourth line", offset: 8, want: lexer.Pos{Offset: 8, Line: 4, Column: 1}},
		{name: "end of source", offset: len(src), want: lexer.Pos{Offset: 9, Line: 4, Column: 2}},
	}
	if len(cases) == 0 {
		t.Fatal("resolve matrix is empty")
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := table.Resolve(tc.offset); got != tc.want {
				t.Fatalf("Resolve(%d) = %+v, want %+v", tc.offset, got, tc.want)
			}
		})
	}
}

func TestLineTableNewlineVariants(t *testing.T) {
	cases := []struct {
		name   string
		src    string
		offset int
		want   lexer.Pos
	}{
		{name: "crlf collapses", src: "a\r\nb", offset: 3, want: lexer.Pos{Offset: 3, Line: 2, Column: 1}},
		{name: "crlf cr byte stays line 1", src: "a\r\nb", offset: 1, want: lexer.Pos{Offset: 1, Line: 1, Column: 2}},
		{name: "lone cr breaks", src: "a\rb", offset: 2, want: lexer.Pos{Offset: 2, Line: 2, Column: 1}},
		{name: "lf breaks", src: "a\nb", offset: 2, want: lexer.Pos{Offset: 2, Line: 2, Column: 1}},
	}
	if len(cases) == 0 {
		t.Fatal("newline matrix is empty")
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := lexer.NewLineTable(tc.src).Resolve(tc.offset); got != tc.want {
				t.Fatalf("Resolve(%d) on %q = %+v, want %+v", tc.offset, tc.src, got, tc.want)
			}
		})
	}
}

func TestLineTableColumnCountsBytes(t *testing.T) {
	// Multi-byte content: columns are byte offsets from the line
	// start, never rune counts (same contract as string values).
	src := "aé\nxy"
	table := lexer.NewLineTable(src)
	// 'é' is 2 bytes: offsets 1..2, newline at 3, second line at 4.
	want := lexer.Pos{Offset: 4, Line: 2, Column: 1}
	if got := table.Resolve(4); got != want {
		t.Fatalf("Resolve(4) = %+v, want %+v", got, want)
	}
	mid := lexer.Pos{Offset: 2, Line: 1, Column: 3}
	if got := table.Resolve(2); got != mid {
		t.Fatalf("Resolve(2) = %+v, want %+v (byte column, not rune)", got, mid)
	}
}

func TestLineTableClampsOffset(t *testing.T) {
	table := lexer.NewLineTable("ab")
	if got := table.Resolve(99); got != (lexer.Pos{Offset: 2, Line: 1, Column: 3}) {
		t.Fatalf("Resolve(99) = %+v, want {2 1 3} (clamped to EOF)", got)
	}
	if got := table.Resolve(-5); got != (lexer.Pos{Offset: 0, Line: 1, Column: 1}) {
		t.Fatalf("Resolve(-5) = %+v, want {0 1 1} (clamped to zero)", got)
	}
	if got := lexer.NewLineTable("").Resolve(0); got != (lexer.Pos{Offset: 0, Line: 1, Column: 1}) {
		t.Fatalf("empty Resolve(0) = %+v, want {0 1 1}", got)
	}
}
