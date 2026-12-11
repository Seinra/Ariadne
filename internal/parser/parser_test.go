package parser_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/Seinra/ariadne/internal/lexer"
	"github.com/Seinra/ariadne/internal/parser"
)

func mustParse(t *testing.T, src string) *parser.Program {
	t.Helper()
	prog, err := parser.Parse(src)
	if err != nil {
		t.Fatalf("Parse(%q) unexpected error: %v", src, err)
	}
	if prog == nil {
		t.Fatalf("Parse(%q) = nil program, want non-nil", src)
	}
	return prog
}

func mustParseError(t *testing.T, src string) *parser.Error {
	t.Helper()
	_, err := parser.Parse(src)
	if err == nil {
		t.Fatalf("Parse(%q) = nil error, want *parser.Error", src)
	}
	var perr *parser.Error
	if !errors.As(err, &perr) {
		t.Fatalf("Parse(%q) error type = %T, want *parser.Error", src, err)
	}
	return perr
}

func TestParseEmptyProgram(t *testing.T) {
	prog := mustParse(t, "")
	if len(prog.Stmts) != 0 {
		t.Fatalf("empty program stmts = %d, want 0", len(prog.Stmts))
	}
	if prog.Span != (lexer.Span{Start: 0, End: 0}) {
		t.Fatalf("empty program span = %+v, want {0 0}", prog.Span)
	}
}

func TestParseLeavesAndCalls(t *testing.T) {
	tests := []struct {
		name  string
		src   string
		check func(t *testing.T, prog *parser.Program)
	}{
		{
			name: "ident carries byte span",
			src:  "foo",
			check: func(t *testing.T, prog *parser.Program) {
				t.Helper()
				if len(prog.Stmts) != 1 {
					t.Fatalf("stmts = %d, want 1", len(prog.Stmts))
				}
				ident, ok := prog.Stmts[0].(*parser.Ident)
				if !ok {
					t.Fatalf("stmt type = %T, want *parser.Ident", prog.Stmts[0])
				}
				if ident.Name != "foo" {
					t.Fatalf("name = %q, want %q", ident.Name, "foo")
				}
				if ident.Span != (lexer.Span{Start: 0, End: 3}) {
					t.Fatalf("span = %+v, want {0 3}", ident.Span)
				}
			},
		},
		{
			name: "int keeps raw text",
			src:  "007",
			check: func(t *testing.T, prog *parser.Program) {
				t.Helper()
				lit, ok := prog.Stmts[0].(*parser.IntLit)
				if !ok {
					t.Fatalf("stmt type = %T, want *parser.IntLit", prog.Stmts[0])
				}
				if lit.Value != "007" {
					t.Fatalf("value = %q, want %q", lit.Value, "007")
				}
				if lit.Span != (lexer.Span{Start: 0, End: 3}) {
					t.Fatalf("span = %+v, want {0 3}", lit.Span)
				}
			},
		},
		{
			name: "string keeps raw quotes",
			src:  `"hi"`,
			check: func(t *testing.T, prog *parser.Program) {
				t.Helper()
				lit, ok := prog.Stmts[0].(*parser.StringLit)
				if !ok {
					t.Fatalf("stmt type = %T, want *parser.StringLit", prog.Stmts[0])
				}
				if lit.Value != `"hi"` {
					t.Fatalf("value = %q, want %q", lit.Value, `"hi"`)
				}
				if lit.Span != (lexer.Span{Start: 0, End: 4}) {
					t.Fatalf("span = %+v, want {0 4}", lit.Span)
				}
			},
		},
		{
			name: "true atom",
			src:  "true",
			check: func(t *testing.T, prog *parser.Program) {
				t.Helper()
				lit, ok := prog.Stmts[0].(*parser.BoolLit)
				if !ok {
					t.Fatalf("stmt type = %T, want *parser.BoolLit", prog.Stmts[0])
				}
				if lit.Val != true {
					t.Fatalf("val = false, want true")
				}
				if lit.Span != (lexer.Span{Start: 0, End: 4}) {
					t.Fatalf("span = %+v, want {0 4}", lit.Span)
				}
			},
		},
		{
			name: "false atom",
			src:  "false",
			check: func(t *testing.T, prog *parser.Program) {
				t.Helper()
				lit, ok := prog.Stmts[0].(*parser.BoolLit)
				if !ok {
					t.Fatalf("stmt type = %T, want *parser.BoolLit", prog.Stmts[0])
				}
				if lit.Val != false {
					t.Fatalf("val = true, want false")
				}
			},
		},
		{
			name: "nil atom",
			src:  "nil",
			check: func(t *testing.T, prog *parser.Program) {
				t.Helper()
				if _, ok := prog.Stmts[0].(*parser.NilLit); !ok {
					t.Fatalf("stmt type = %T, want *parser.NilLit", prog.Stmts[0])
				}
			},
		},
		{
			name: "empty call",
			src:  "f()",
			check: func(t *testing.T, prog *parser.Program) {
				t.Helper()
				call, ok := prog.Stmts[0].(*parser.CallExpr)
				if !ok {
					t.Fatalf("stmt type = %T, want *parser.CallExpr", prog.Stmts[0])
				}
				if call.Func.Name != "f" {
					t.Fatalf("func = %q, want %q", call.Func.Name, "f")
				}
				if len(call.Args) != 0 {
					t.Fatalf("args = %d, want 0", len(call.Args))
				}
				if call.Span != (lexer.Span{Start: 0, End: 3}) {
					t.Fatalf("span = %+v, want {0 3}", call.Span)
				}
			},
		},
		{
			name: "call with args and spans",
			src:  "f(x, 1)",
			check: func(t *testing.T, prog *parser.Program) {
				t.Helper()
				call, ok := prog.Stmts[0].(*parser.CallExpr)
				if !ok {
					t.Fatalf("stmt type = %T, want *parser.CallExpr", prog.Stmts[0])
				}
				if len(call.Args) != 2 {
					t.Fatalf("args = %d, want 2", len(call.Args))
				}
				first, ok := call.Args[0].(*parser.Ident)
				if !ok || first.Name != "x" || first.Span != (lexer.Span{Start: 2, End: 3}) {
					t.Fatalf("arg0 = %+v, want Ident x {2 3}", call.Args[0])
				}
				second, ok := call.Args[1].(*parser.IntLit)
				if !ok || second.Value != "1" || second.Span != (lexer.Span{Start: 5, End: 6}) {
					t.Fatalf("arg1 = %+v, want IntLit 1 {5 6}", call.Args[1])
				}
				if call.Span != (lexer.Span{Start: 0, End: 7}) {
					t.Fatalf("span = %+v, want {0 7}", call.Span)
				}
				if prog.Span != (lexer.Span{Start: 0, End: 7}) {
					t.Fatalf("program span = %+v, want {0 7}", prog.Span)
				}
			},
		},
		{
			name: "nested calls",
			src:  "f(g(x), true)",
			check: func(t *testing.T, prog *parser.Program) {
				t.Helper()
				call, ok := prog.Stmts[0].(*parser.CallExpr)
				if !ok {
					t.Fatalf("stmt type = %T, want *parser.CallExpr", prog.Stmts[0])
				}
				if call.Span != (lexer.Span{Start: 0, End: 13}) {
					t.Fatalf("span = %+v, want {0 13}", call.Span)
				}
				inner, ok := call.Args[0].(*parser.CallExpr)
				if !ok {
					t.Fatalf("arg0 type = %T, want *parser.CallExpr", call.Args[0])
				}
				if inner.Func.Name != "g" || inner.Span != (lexer.Span{Start: 2, End: 6}) {
					t.Fatalf("inner = %+v, want g {2 6}", inner)
				}
				flag, ok := call.Args[1].(*parser.BoolLit)
				if !ok || flag.Val != true || flag.Span != (lexer.Span{Start: 8, End: 12}) {
					t.Fatalf("arg1 = %+v, want BoolLit true {8 12}", call.Args[1])
				}
			},
		},
		{
			name: "trailing comma in call",
			src:  "f(x,)",
			check: func(t *testing.T, prog *parser.Program) {
				t.Helper()
				call, ok := prog.Stmts[0].(*parser.CallExpr)
				if !ok {
					t.Fatalf("stmt type = %T, want *parser.CallExpr", prog.Stmts[0])
				}
				if len(call.Args) != 1 {
					t.Fatalf("args = %d, want 1", len(call.Args))
				}
			},
		},
		{
			name: "juxtaposed statements across newline",
			src:  "f(x)\ng(y)",
			check: func(t *testing.T, prog *parser.Program) {
				t.Helper()
				if len(prog.Stmts) != 2 {
					t.Fatalf("stmts = %d, want 2", len(prog.Stmts))
				}
			},
		},
		{
			name: "semicolons separate statements",
			src:  "f(x); g(y);",
			check: func(t *testing.T, prog *parser.Program) {
				t.Helper()
				if len(prog.Stmts) != 2 {
					t.Fatalf("stmts = %d, want 2", len(prog.Stmts))
				}
				second, ok := prog.Stmts[1].(*parser.CallExpr)
				if !ok {
					t.Fatalf("stmt1 type = %T, want *parser.CallExpr", prog.Stmts[1])
				}
				if second.Span != (lexer.Span{Start: 6, End: 10}) {
					t.Fatalf("second span = %+v, want {6 10}", second.Span)
				}
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			prog := mustParse(t, tc.src)
			tc.check(t, prog)
		})
	}
}

func TestParseBlocksAndIf(t *testing.T) {
	tests := []struct {
		name  string
		src   string
		check func(t *testing.T, prog *parser.Program)
	}{
		{
			name: "bare block",
			src:  "{ f(x) }",
			check: func(t *testing.T, prog *parser.Program) {
				t.Helper()
				block, ok := prog.Stmts[0].(*parser.Block)
				if !ok {
					t.Fatalf("stmt type = %T, want *parser.Block", prog.Stmts[0])
				}
				if block.Span != (lexer.Span{Start: 0, End: 8}) {
					t.Fatalf("span = %+v, want {0 8}", block.Span)
				}
				if len(block.Stmts) != 1 {
					t.Fatalf("block stmts = %d, want 1", len(block.Stmts))
				}
				call, ok := block.Stmts[0].(*parser.CallExpr)
				if !ok || call.Span != (lexer.Span{Start: 2, End: 6}) {
					t.Fatalf("inner = %+v, want CallExpr {2 6}", block.Stmts[0])
				}
			},
		},
		{
			name: "if without else",
			src:  "if x { y }",
			check: func(t *testing.T, prog *parser.Program) {
				t.Helper()
				stmt, ok := prog.Stmts[0].(*parser.IfStmt)
				if !ok {
					t.Fatalf("stmt type = %T, want *parser.IfStmt", prog.Stmts[0])
				}
				if stmt.Span != (lexer.Span{Start: 0, End: 10}) {
					t.Fatalf("span = %+v, want {0 10}", stmt.Span)
				}
				cond, ok := stmt.Cond.(*parser.Ident)
				if !ok || cond.Name != "x" || cond.Span != (lexer.Span{Start: 3, End: 4}) {
					t.Fatalf("cond = %+v, want Ident x {3 4}", stmt.Cond)
				}
				if stmt.Then.Span != (lexer.Span{Start: 5, End: 10}) {
					t.Fatalf("then span = %+v, want {5 10}", stmt.Then.Span)
				}
				if stmt.Else != nil {
					t.Fatalf("else = %+v, want nil", stmt.Else)
				}
			},
		},
		{
			name: "if else",
			src:  "if x { y } else { z }",
			check: func(t *testing.T, prog *parser.Program) {
				t.Helper()
				stmt := prog.Stmts[0].(*parser.IfStmt)
				if stmt.Span != (lexer.Span{Start: 0, End: 21}) {
					t.Fatalf("span = %+v, want {0 21}", stmt.Span)
				}
				alt, ok := stmt.Else.(*parser.Block)
				if !ok {
					t.Fatalf("else type = %T, want *parser.Block", stmt.Else)
				}
				if alt.Span != (lexer.Span{Start: 16, End: 21}) {
					t.Fatalf("else span = %+v, want {16 21}", alt.Span)
				}
				branch, ok := alt.Stmts[0].(*parser.Ident)
				if !ok || branch.Name != "z" || branch.Span != (lexer.Span{Start: 18, End: 19}) {
					t.Fatalf("else[0] = %+v, want Ident z {18 19}", alt.Stmts[0])
				}
			},
		},
		{
			name: "else if chains",
			src:  "if a { b } else if c { d }",
			check: func(t *testing.T, prog *parser.Program) {
				t.Helper()
				stmt := prog.Stmts[0].(*parser.IfStmt)
				if stmt.Span != (lexer.Span{Start: 0, End: 26}) {
					t.Fatalf("span = %+v, want {0 26}", stmt.Span)
				}
				chain, ok := stmt.Else.(*parser.IfStmt)
				if !ok {
					t.Fatalf("else type = %T, want *parser.IfStmt", stmt.Else)
				}
				if chain.Span != (lexer.Span{Start: 16, End: 26}) {
					t.Fatalf("chain span = %+v, want {16 26}", chain.Span)
				}
				cond, ok := chain.Cond.(*parser.Ident)
				if !ok || cond.Name != "c" {
					t.Fatalf("chain cond = %+v, want Ident c", chain.Cond)
				}
			},
		},
		{
			name: "if err nil comparison needs no special syntax",
			src:  "if err != nil { ok }",
			check: func(t *testing.T, prog *parser.Program) {
				t.Helper()
				stmt := prog.Stmts[0].(*parser.IfStmt)
				if stmt.Span != (lexer.Span{Start: 0, End: 20}) {
					t.Fatalf("span = %+v, want {0 20}", stmt.Span)
				}
				cond, ok := stmt.Cond.(*parser.BinaryExpr)
				if !ok {
					t.Fatalf("cond type = %T, want *parser.BinaryExpr", stmt.Cond)
				}
				if cond.Op != lexer.NotEq {
					t.Fatalf("op = %v, want !=", cond.Op)
				}
				if cond.Span != (lexer.Span{Start: 3, End: 13}) {
					t.Fatalf("cond span = %+v, want {3 13}", cond.Span)
				}
				left, ok := cond.Left.(*parser.Ident)
				if !ok || left.Name != "err" {
					t.Fatalf("left = %+v, want Ident err", cond.Left)
				}
				if _, ok := cond.Right.(*parser.NilLit); !ok {
					t.Fatalf("right type = %T, want *parser.NilLit", cond.Right)
				}
			},
		},
		{
			name: "arithmetic precedence",
			src:  "a + b * c",
			check: func(t *testing.T, prog *parser.Program) {
				t.Helper()
				outer, ok := prog.Stmts[0].(*parser.BinaryExpr)
				if !ok || outer.Op != lexer.Plus {
					t.Fatalf("outer = %+v, want BinaryExpr +", prog.Stmts[0])
				}
				if outer.Span != (lexer.Span{Start: 0, End: 9}) {
					t.Fatalf("outer span = %+v, want {0 9}", outer.Span)
				}
				inner, ok := outer.Right.(*parser.BinaryExpr)
				if !ok || inner.Op != lexer.Star {
					t.Fatalf("right = %+v, want BinaryExpr *", outer.Right)
				}
				if inner.Span != (lexer.Span{Start: 4, End: 9}) {
					t.Fatalf("inner span = %+v, want {4 9}", inner.Span)
				}
			},
		},
		{
			name: "unary not",
			src:  "!ok",
			check: func(t *testing.T, prog *parser.Program) {
				t.Helper()
				neg, ok := prog.Stmts[0].(*parser.UnaryExpr)
				if !ok || neg.Op != lexer.Not {
					t.Fatalf("stmt = %+v, want UnaryExpr !", prog.Stmts[0])
				}
				if neg.Span != (lexer.Span{Start: 0, End: 3}) {
					t.Fatalf("span = %+v, want {0 3}", neg.Span)
				}
				operand, ok := neg.Operand.(*parser.Ident)
				if !ok || operand.Span != (lexer.Span{Start: 1, End: 3}) {
					t.Fatalf("operand = %+v, want Ident {1 3}", neg.Operand)
				}
			},
		},
		{
			name: "parenthesized condition",
			src:  "if (x) { y }",
			check: func(t *testing.T, prog *parser.Program) {
				t.Helper()
				stmt := prog.Stmts[0].(*parser.IfStmt)
				cond, ok := stmt.Cond.(*parser.Ident)
				if !ok || cond.Name != "x" || cond.Span != (lexer.Span{Start: 4, End: 5}) {
					t.Fatalf("cond = %+v, want Ident x {4 5}", stmt.Cond)
				}
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			prog := mustParse(t, tc.src)
			if len(prog.Stmts) != 1 {
				t.Fatalf("Parse(%q) stmts = %d, want 1", tc.src, len(prog.Stmts))
			}
			tc.check(t, prog)
		})
	}
}

func TestParseConsumesLexerTokenStream(t *testing.T) {
	// The parser is the first production caller of the T1/T2 lexer
	// (lexer.Scan): comments are skipped through the token stream,
	// resolving the T1 orphan seam.
	withComment := mustParse(t, "if /*c*/ x { y }")
	bare := mustParse(t, "if x { y }")
	withIf, ok := withComment.Stmts[0].(*parser.IfStmt)
	if !ok {
		t.Fatalf("stmt type = %T, want *parser.IfStmt", withComment.Stmts[0])
	}
	bareIf := bare.Stmts[0].(*parser.IfStmt)
	if withIf.Cond.(*parser.Ident).Name != bareIf.Cond.(*parser.Ident).Name {
		t.Fatalf("cond via comment stream = %v, want %v", withIf.Cond, bareIf.Cond)
	}

	toks, err := lexer.Scan("f(x)")
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	prog, err := parser.ParseTokens(toks, "f(x)")
	if err != nil {
		t.Fatalf("ParseTokens: %v", err)
	}
	call, ok := prog.Stmts[0].(*parser.CallExpr)
	if !ok || call.Func.Name != "f" || call.Span != (lexer.Span{Start: 0, End: 4}) {
		t.Fatalf("ParseTokens stmt = %+v, want CallExpr f {0 4}", prog.Stmts[0])
	}
}

func TestParseErrorsCarryPosition(t *testing.T) {
	tests := []struct {
		name     string
		src      string
		wantPart string
		wantPos  lexer.Pos
		wantSpan lexer.Span
	}{
		{name: "for statement waits for T4", src: "for", wantPart: "for", wantPos: lexer.Pos{Offset: 0, Line: 1, Column: 1}, wantSpan: lexer.Span{Start: 0, End: 3}},
		{name: "for inside block needs binding", src: "{ for }", wantPart: "for", wantPos: lexer.Pos{Offset: 6, Line: 1, Column: 7}, wantSpan: lexer.Span{Start: 6, End: 7}},
		{name: "for on second line", src: "if x { y }\nfor", wantPart: "for", wantPos: lexer.Pos{Offset: 11, Line: 2, Column: 1}, wantSpan: lexer.Span{Start: 11, End: 14}},
		{name: "stray brace", src: "}", wantPart: "expected expression", wantPos: lexer.Pos{Offset: 0, Line: 1, Column: 1}, wantSpan: lexer.Span{Start: 0, End: 1}},
		{name: "else without if", src: "else { }", wantPart: "expected expression", wantPos: lexer.Pos{Offset: 0, Line: 1, Column: 1}, wantSpan: lexer.Span{Start: 0, End: 4}},
		{name: "missing rparen hits EOF", src: "f(x", wantPart: "end of input", wantPos: lexer.Pos{Offset: 3, Line: 1, Column: 4}, wantSpan: lexer.Span{Start: 3, End: 3}},
		{name: "missing then block hits EOF", src: "if x", wantPart: "end of input", wantPos: lexer.Pos{Offset: 4, Line: 1, Column: 5}, wantSpan: lexer.Span{Start: 4, End: 4}},
		{name: "missing close brace hits EOF", src: "if x { y", wantPart: "end of input", wantPos: lexer.Pos{Offset: 8, Line: 1, Column: 9}, wantSpan: lexer.Span{Start: 8, End: 8}},
		{name: "missing condition", src: "if { y }", wantPart: "expected expression", wantPos: lexer.Pos{Offset: 3, Line: 1, Column: 4}, wantSpan: lexer.Span{Start: 3, End: 4}},
		{name: "missing arg", src: "f(,)", wantPart: "expected expression", wantPos: lexer.Pos{Offset: 2, Line: 1, Column: 3}, wantSpan: lexer.Span{Start: 2, End: 3}},
		{name: "non ident callee", src: "true(x)", wantPart: "identifier", wantPos: lexer.Pos{Offset: 4, Line: 1, Column: 5}, wantSpan: lexer.Span{Start: 4, End: 5}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := mustParseError(t, tc.src)
			if !strings.Contains(got.Msg, tc.wantPart) {
				t.Fatalf("msg = %q, want substring %q", got.Msg, tc.wantPart)
			}
			if got.Pos != tc.wantPos {
				t.Fatalf("pos = %+v, want %+v", got.Pos, tc.wantPos)
			}
			if got.Span != tc.wantSpan {
				t.Fatalf("span = %+v, want %+v", got.Span, tc.wantSpan)
			}
			if got.Error() == "" {
				t.Fatal("Error() is empty")
			}
		})
	}
}

func TestParsePassesLexerErrorsThrough(t *testing.T) {
	_, err := parser.Parse(`"abc`)
	if err == nil {
		t.Fatal("Parse = nil, want lexer error for unterminated string")
	}
	var lexErr *lexer.Error
	if !errors.As(err, &lexErr) {
		t.Fatalf("error type = %T, want *lexer.Error", err)
	}
	var parseErr *parser.Error
	if errors.As(err, &parseErr) {
		t.Fatalf("error = %v, want no *parser.Error for lexer failures", err)
	}
}

func TestParserErrorAfterBlockCommentNewlines(t *testing.T) {
	// R2-newline-drift parity: LineTable.Resolve must agree with the lexer on
	// CRLF collapsing and lone-CR breaks after a block comment.
	// NOTE: the bad token must lex cleanly (`$` would fail in the
	// lexer as *lexer.Error); `if {` fails in the parser instead.
	_, err := parser.Parse("/* a\rb */ if {")
	if err == nil {
		t.Fatal("Parse = nil, want error after comment")
	}
	var perr *parser.Error
	if !errors.As(err, &perr) {
		t.Fatalf("error type = %T, want *parser.Error", err)
	}
	want := lexer.Pos{Offset: 13, Line: 2, Column: 9}
	if perr.Pos != want {
		t.Fatalf("pos = %+v, want %+v", perr.Pos, want)
	}
	if perr.Span.Start != 13 {
		t.Fatalf("error span start = %d, want 13", perr.Span.Start)
	}
}

func TestParseForInBlock(t *testing.T) {
	// T4: `for x in xs { }` parses ONLY in Block bodies.
	src := "{ for x in xs { f(x) } }"
	prog := mustParse(t, src)
	if len(prog.Stmts) != 1 {
		t.Fatalf("stmts = %d, want 1", len(prog.Stmts))
	}
	block, ok := prog.Stmts[0].(*parser.Block)
	if !ok {
		t.Fatalf("stmt type = %T, want *parser.Block", prog.Stmts[0])
	}
	if block.Span != (lexer.Span{Start: 0, End: 24}) {
		t.Fatalf("block span = %+v, want {0 24}", block.Span)
	}
	if len(block.Stmts) != 1 {
		t.Fatalf("block stmts = %d, want 1", len(block.Stmts))
	}
	loop, ok := block.Stmts[0].(*parser.ForStmt)
	if !ok {
		t.Fatalf("stmt type = %T, want *parser.ForStmt", block.Stmts[0])
	}
	if loop.Var == nil || loop.Var.Name != "x" || loop.Var.Span != (lexer.Span{Start: 6, End: 7}) {
		t.Fatalf("var = %+v, want Ident x {6 7}", loop.Var)
	}
	iter, ok := loop.Iter.(*parser.Ident)
	if !ok || iter.Name != "xs" || iter.Span != (lexer.Span{Start: 11, End: 13}) {
		t.Fatalf("iter = %+v, want Ident xs {11 13}", loop.Iter)
	}
	if loop.Body == nil || loop.Body.Span != (lexer.Span{Start: 14, End: 22}) {
		t.Fatalf("body span = %+v, want {14 22}", loop.Body)
	}
	if loop.Span != (lexer.Span{Start: 2, End: 22}) {
		t.Fatalf("for span = %+v, want {2 22}", loop.Span)
	}
	if len(loop.Body.Stmts) != 1 {
		t.Fatalf("body stmts = %d, want 1", len(loop.Body.Stmts))
	}
	call, ok := loop.Body.Stmts[0].(*parser.CallExpr)
	if !ok || call.Span != (lexer.Span{Start: 16, End: 20}) {
		t.Fatalf("body[0] = %+v, want CallExpr {16 20}", loop.Body.Stmts[0])
	}
}

func TestParseTopLevelForRejected(t *testing.T) {
	// T4: Program-level `for` is a positioned rejection naming the top-level rule.
	tests := []struct {
		name     string
		src      string
		wantPos  lexer.Pos
		wantSpan lexer.Span
	}{
		{name: "top level single line", src: "for x in xs { f(x) }", wantPos: lexer.Pos{Offset: 0, Line: 1, Column: 1}, wantSpan: lexer.Span{Start: 0, End: 3}},
		{name: "top level second line", src: "if x { y }\nfor x in xs { y }", wantPos: lexer.Pos{Offset: 11, Line: 2, Column: 1}, wantSpan: lexer.Span{Start: 11, End: 14}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := mustParseError(t, tc.src)
			for _, part := range []string{"for", "Program", "rule"} {
				if !strings.Contains(got.Msg, part) {
					t.Fatalf("msg = %q, want substring %q", got.Msg, part)
				}
			}
			if got.Pos != tc.wantPos {
				t.Fatalf("pos = %+v, want %+v", got.Pos, tc.wantPos)
			}
			if got.Span != tc.wantSpan {
				t.Fatalf("span = %+v, want %+v", got.Span, tc.wantSpan)
			}
		})
	}
}

func TestParseReservedRejected(t *testing.T) {
	// T4: any Reserved token in statement/expression position is a
	// positioned error naming the word and the rule.
	// T17: `def` left the surface for the Def keyword.
	words := []string{"func", "import", "package", "go", "defer", "chan", "load", "lambda", "spawn", "race", "cancel", "await", "yield", "class", "global", "nonlocal", "async"}
	for _, w := range words {
		t.Run("stmt "+w, func(t *testing.T) {
			got := mustParseError(t, w)
			if !strings.Contains(got.Msg, w) {
				t.Fatalf("msg = %q, want word %q", got.Msg, w)
			}
			for _, part := range []string{"reserved", "rule"} {
				if !strings.Contains(got.Msg, part) {
					t.Fatalf("msg = %q, want substring %q", got.Msg, part)
				}
			}
			wantPos := lexer.Pos{Offset: 0, Line: 1, Column: 1}
			wantSpan := lexer.Span{Start: 0, End: len(w)}
			if got.Pos != wantPos {
				t.Fatalf("pos = %+v, want %+v", got.Pos, wantPos)
			}
			if got.Span != wantSpan {
				t.Fatalf("span = %+v, want %+v", got.Span, wantSpan)
			}
		})
		t.Run("expr "+w, func(t *testing.T) {
			src := "f(" + w + ")"
			got := mustParseError(t, src)
			if !strings.Contains(got.Msg, w) {
				t.Fatalf("msg = %q, want word %q", got.Msg, w)
			}
			for _, part := range []string{"reserved", "rule"} {
				if !strings.Contains(got.Msg, part) {
					t.Fatalf("msg = %q, want substring %q", got.Msg, part)
				}
			}
			wantPos := lexer.Pos{Offset: 2, Line: 1, Column: 3}
			wantSpan := lexer.Span{Start: 2, End: 2 + len(w)}
			if got.Pos != wantPos {
				t.Fatalf("pos = %+v, want %+v", got.Pos, wantPos)
			}
			if got.Span != wantSpan {
				t.Fatalf("span = %+v, want %+v", got.Span, wantSpan)
			}
		})
	}
}

func TestParseForWithoutIn(t *testing.T) {
	// T4: `for` without the `in` match rejects at the offending token.
	tests := []struct {
		name     string
		src      string
		wantPos  lexer.Pos
		wantSpan lexer.Span
	}{
		{name: "missing in before brace", src: "{ for x { y } }", wantPos: lexer.Pos{Offset: 8, Line: 1, Column: 9}, wantSpan: lexer.Span{Start: 8, End: 9}},
		{name: "ident where in expected", src: "{ for x xs { y } }", wantPos: lexer.Pos{Offset: 8, Line: 1, Column: 9}, wantSpan: lexer.Span{Start: 8, End: 10}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := mustParseError(t, tc.src)
			for _, part := range []string{"in", "for", "rule"} {
				if !strings.Contains(got.Msg, part) {
					t.Fatalf("msg = %q, want substring %q", got.Msg, part)
				}
			}
			if got.Pos != tc.wantPos {
				t.Fatalf("pos = %+v, want %+v", got.Pos, tc.wantPos)
			}
			if got.Span != tc.wantSpan {
				t.Fatalf("span = %+v, want %+v", got.Span, tc.wantSpan)
			}
		})
	}
}

func TestParseForNonIdentBinding(t *testing.T) {
	// T4: the `for` binding must be a plain Ident.
	tests := []struct {
		name     string
		src      string
		wantPart []string
		wantPos  lexer.Pos
		wantSpan lexer.Span
	}{
		{name: "int binding", src: "{ for 1 in xs { y } }", wantPart: []string{"identifier", "binding", "for", "rule"}, wantPos: lexer.Pos{Offset: 6, Line: 1, Column: 7}, wantSpan: lexer.Span{Start: 6, End: 7}},
		{name: "string binding", src: "{ for \"x\" in xs { y } }", wantPart: []string{"identifier", "binding", "for", "rule"}, wantPos: lexer.Pos{Offset: 6, Line: 1, Column: 7}, wantSpan: lexer.Span{Start: 6, End: 9}},
		{name: "keyword binding", src: "{ for true in xs { y } }", wantPart: []string{"identifier", "binding", "for", "rule"}, wantPos: lexer.Pos{Offset: 6, Line: 1, Column: 7}, wantSpan: lexer.Span{Start: 6, End: 10}},
		{name: "reserved binding", src: "{ for func in xs { y } }", wantPart: []string{"func", "reserved", "for", "rule"}, wantPos: lexer.Pos{Offset: 6, Line: 1, Column: 7}, wantSpan: lexer.Span{Start: 6, End: 10}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := mustParseError(t, tc.src)
			for _, part := range tc.wantPart {
				if !strings.Contains(got.Msg, part) {
					t.Fatalf("msg = %q, want substring %q", got.Msg, part)
				}
			}
			if got.Pos != tc.wantPos {
				t.Fatalf("pos = %+v, want %+v", got.Pos, tc.wantPos)
			}
			if got.Span != tc.wantSpan {
				t.Fatalf("span = %+v, want %+v", got.Span, tc.wantSpan)
			}
		})
	}
}

func TestParseNestedForInBlock(t *testing.T) {
	// T4: for-in-block nests (block bodies only, never top level).
	src := "{ for x in xs { for y in ys { f(x) } } }"
	prog := mustParse(t, src)
	outer, ok := prog.Stmts[0].(*parser.Block)
	if !ok {
		t.Fatalf("stmt type = %T, want *parser.Block", prog.Stmts[0])
	}
	if len(outer.Stmts) != 1 {
		t.Fatalf("outer stmts = %d, want 1", len(outer.Stmts))
	}
	first, ok := outer.Stmts[0].(*parser.ForStmt)
	if !ok {
		t.Fatalf("outer[0] type = %T, want *parser.ForStmt", outer.Stmts[0])
	}
	if first.Var.Name != "x" {
		t.Fatalf("outer var = %q, want x", first.Var.Name)
	}
	if len(first.Body.Stmts) != 1 {
		t.Fatalf("outer body stmts = %d, want 1", len(first.Body.Stmts))
	}
	inner, ok := first.Body.Stmts[0].(*parser.ForStmt)
	if !ok {
		t.Fatalf("inner type = %T, want *parser.ForStmt", first.Body.Stmts[0])
	}
	if inner.Var.Name != "y" {
		t.Fatalf("inner var = %q, want y", inner.Var.Name)
	}
	it, ok := inner.Iter.(*parser.Ident)
	if !ok || it.Name != "ys" {
		t.Fatalf("inner iter = %+v, want Ident ys", inner.Iter)
	}
	if inner.Span.Start <= first.Span.Start || inner.Span.End >= first.Span.End {
		t.Fatalf("inner span %+v not nested in outer %+v", inner.Span, first.Span)
	}
	if first.Span.Start != 2 {
		t.Fatalf("outer for span = %+v, want start 2", first.Span)
	}
	// for inside if-branch blocks also parses (branch bodies are Blocks).
	prog = mustParse(t, "if c { for x in xs { f(x) } }")
	cond, ok := prog.Stmts[0].(*parser.IfStmt)
	if !ok {
		t.Fatalf("stmt type = %T, want *parser.IfStmt", prog.Stmts[0])
	}
	if len(cond.Then.Stmts) != 1 {
		t.Fatalf("then stmts = %d, want 1", len(cond.Then.Stmts))
	}
	if _, ok := cond.Then.Stmts[0].(*parser.ForStmt); !ok {
		t.Fatalf("then[0] type = %T, want *parser.ForStmt", cond.Then.Stmts[0])
	}
}

func TestInStaysIdentParsing(t *testing.T) {
	// T4: `in` is an ordinary Ident everywhere else.
	prog := mustParse(t, "in")
	ident, ok := prog.Stmts[0].(*parser.Ident)
	if !ok || ident.Name != "in" || ident.Span != (lexer.Span{Start: 0, End: 2}) {
		t.Fatalf("stmt = %+v, want Ident in {0 2}", prog.Stmts[0])
	}
	prog = mustParse(t, "f(in)")
	call, ok := prog.Stmts[0].(*parser.CallExpr)
	if !ok || len(call.Args) != 1 {
		t.Fatalf("stmt = %+v, want CallExpr with 1 arg", prog.Stmts[0])
	}
	arg, ok := call.Args[0].(*parser.Ident)
	if !ok || arg.Name != "in" || arg.Span != (lexer.Span{Start: 2, End: 4}) {
		t.Fatalf("arg = %+v, want Ident in {2 4}", call.Args[0])
	}
	prog = mustParse(t, "if in { in }")
	stmt, ok := prog.Stmts[0].(*parser.IfStmt)
	if !ok {
		t.Fatalf("stmt type = %T, want *parser.IfStmt", prog.Stmts[0])
	}
	cond, ok := stmt.Cond.(*parser.Ident)
	if !ok || cond.Name != "in" {
		t.Fatalf("cond = %+v, want Ident in", stmt.Cond)
	}
	// `in` works as the for binding and as the iterable.
	prog = mustParse(t, "{ for in in xs { in } }")
	block := prog.Stmts[0].(*parser.Block)
	loop, ok := block.Stmts[0].(*parser.ForStmt)
	if !ok {
		t.Fatalf("stmt type = %T, want *parser.ForStmt", block.Stmts[0])
	}
	if loop.Var.Name != "in" {
		t.Fatalf("var = %q, want in", loop.Var.Name)
	}
	prog = mustParse(t, "{ for x in in { x } }")
	block = prog.Stmts[0].(*parser.Block)
	loop, ok = block.Stmts[0].(*parser.ForStmt)
	if !ok {
		t.Fatalf("stmt type = %T, want *parser.ForStmt", block.Stmts[0])
	}
	it, ok := loop.Iter.(*parser.Ident)
	if !ok || it.Name != "in" {
		t.Fatalf("iter = %+v, want Ident in", loop.Iter)
	}
}
