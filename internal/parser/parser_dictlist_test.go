package parser_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/Seinra/ariadne/internal/lexer"
	"github.com/Seinra/ariadne/internal/parser"
)

// T11: literales dict/list + index. Lexer ya traía `{ } [ ] , :`
// (T1); aquí solo gramática: DictLit/ListLit/IndexExpr con eval
// ordenado futuro. `{}` en statement sigue Block (compat T1-T10);
// `{}` como valor solo en posiciones de expresión.

func TestParseListLit(t *testing.T) {
	prog := mustParse(t, "[1, 2]")
	if len(prog.Stmts) != 1 {
		t.Fatalf("stmts = %d, want 1", len(prog.Stmts))
	}
	list, ok := prog.Stmts[0].(*parser.ListLit)
	if !ok {
		t.Fatalf("stmt type = %T, want *parser.ListLit", prog.Stmts[0])
	}
	if len(list.Elems) != 2 {
		t.Fatalf("elems = %d, want 2", len(list.Elems))
	}
	if list.Span != (lexer.Span{Start: 0, End: 6}) {
		t.Fatalf("span = %+v, want {0 6}", list.Span)
	}
}

func TestParseListEmpty(t *testing.T) {
	prog := mustParse(t, "[]")
	list, ok := prog.Stmts[0].(*parser.ListLit)
	if !ok {
		t.Fatalf("stmt type = %T, want *parser.ListLit", prog.Stmts[0])
	}
	if len(list.Elems) != 0 {
		t.Fatalf("elems = %d, want 0", len(list.Elems))
	}
}

func TestParseDictLit(t *testing.T) {
	prog := mustParse(t, `{"a": 1}`)
	if len(prog.Stmts) != 1 {
		t.Fatalf("stmts = %d, want 1", len(prog.Stmts))
	}
	dict, ok := prog.Stmts[0].(*parser.DictLit)
	if !ok {
		t.Fatalf("stmt type = %T, want *parser.DictLit", prog.Stmts[0])
	}
	if len(dict.Keys) != 1 || len(dict.Values) != 1 {
		t.Fatalf("pairs = %d/%d, want 1/1", len(dict.Keys), len(dict.Values))
	}
}

func TestParseIndexExpr(t *testing.T) {
	prog := mustParse(t, "a[0]")
	idx, ok := prog.Stmts[0].(*parser.IndexExpr)
	if !ok {
		t.Fatalf("stmt type = %T, want *parser.IndexExpr", prog.Stmts[0])
	}
	base, ok := idx.Base.(*parser.Ident)
	if !ok || base.Name != "a" {
		t.Fatalf("base = %+v, want Ident a", idx.Base)
	}
}

func TestParseBlockStillBlock(t *testing.T) {
	// `{ 1 }` sigue siendo Block, no DictLit (desambiguación por `:`).
	prog := mustParse(t, "{ 1 }")
	if _, ok := prog.Stmts[0].(*parser.Block); !ok {
		t.Fatalf("stmt type = %T, want *parser.Block", prog.Stmts[0])
	}
}

func TestParseListShapes(t *testing.T) {
	tests := []struct {
		name  string
		src   string
		elems int
		span  lexer.Span
	}{
		{name: "single", src: "[1]", elems: 1, span: lexer.Span{Start: 0, End: 3}},
		{name: "trailing comma", src: "[1,]", elems: 1, span: lexer.Span{Start: 0, End: 4}},
		{name: "nested", src: "[[1]]", elems: 1, span: lexer.Span{Start: 0, End: 5}},
		{name: "mixed exprs", src: `[1, "a", true]`, elems: 3, span: lexer.Span{Start: 0, End: 14}},
		{name: "empty dict inside", src: "[{}]", elems: 1, span: lexer.Span{Start: 0, End: 4}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			prog := mustParse(t, tc.src)
			list, ok := prog.Stmts[0].(*parser.ListLit)
			if !ok {
				t.Fatalf("stmt type = %T, want *parser.ListLit", prog.Stmts[0])
			}
			if len(list.Elems) != tc.elems {
				t.Fatalf("elems = %d, want %d", len(list.Elems), tc.elems)
			}
			if list.Span != tc.span {
				t.Fatalf("span = %+v, want %+v", list.Span, tc.span)
			}
		})
	}
	// Nested inner is a ListLit; `[{}]` inner is an empty DictLit.
	inner := mustParse(t, "[[1]]").Stmts[0].(*parser.ListLit)
	if _, ok := inner.Elems[0].(*parser.ListLit); !ok {
		t.Fatalf("inner type = %T, want *parser.ListLit", inner.Elems[0])
	}
	emptyDict := mustParse(t, "[{}]").Stmts[0].(*parser.ListLit)
	dict, ok := emptyDict.Elems[0].(*parser.DictLit)
	if !ok {
		t.Fatalf("inner type = %T, want *parser.DictLit", emptyDict.Elems[0])
	}
	if len(dict.Keys) != 0 {
		t.Fatalf("empty dict keys = %d, want 0", len(dict.Keys))
	}
}

func TestParseDictShapes(t *testing.T) {
	prog := mustParse(t, `{"b": 2, "a": 1}`)
	dict, ok := prog.Stmts[0].(*parser.DictLit)
	if !ok {
		t.Fatalf("stmt type = %T, want *parser.DictLit", prog.Stmts[0])
	}
	if len(dict.Keys) != 2 || len(dict.Values) != 2 {
		t.Fatalf("pairs = %d/%d, want 2/2", len(dict.Keys), len(dict.Values))
	}
	// Source order preserved (render sorts, parser does not).
	if dict.Keys[0].Value != `"b"` || dict.Keys[1].Value != `"a"` {
		t.Fatalf("keys = %q %q, want source order b a", dict.Keys[0].Value, dict.Keys[1].Value)
	}
	if dict.Span != (lexer.Span{Start: 0, End: 16}) {
		t.Fatalf("span = %+v, want {0 16}", dict.Span)
	}
	// Trailing comma.
	trailing := mustParse(t, `{"a": 1,}`).Stmts[0].(*parser.DictLit)
	if len(trailing.Keys) != 1 {
		t.Fatalf("trailing keys = %d, want 1", len(trailing.Keys))
	}
	// Empty dict as call arg (expression position).
	call := mustParse(t, `f({})`).Stmts[0].(*parser.CallExpr)
	empty, ok := call.Args[0].(*parser.DictLit)
	if !ok {
		t.Fatalf("arg type = %T, want *parser.DictLit", call.Args[0])
	}
	if len(empty.Keys) != 0 {
		t.Fatalf("empty dict keys = %d, want 0", len(empty.Keys))
	}
	// Nested list value.
	nested := mustParse(t, `{"a": [1]}`).Stmts[0].(*parser.DictLit)
	if _, ok := nested.Values[0].(*parser.ListLit); !ok {
		t.Fatalf("value type = %T, want *parser.ListLit", nested.Values[0])
	}
}

func TestParseIndexShapes(t *testing.T) {
	// Chained: a[0][1] is Index(Index(a,0),1).
	prog := mustParse(t, "a[0][1]")
	outer, ok := prog.Stmts[0].(*parser.IndexExpr)
	if !ok {
		t.Fatalf("stmt type = %T, want *parser.IndexExpr", prog.Stmts[0])
	}
	if _, ok := outer.Base.(*parser.IndexExpr); !ok {
		t.Fatalf("outer base type = %T, want *parser.IndexExpr", outer.Base)
	}
	if outer.Span != (lexer.Span{Start: 0, End: 7}) {
		t.Fatalf("span = %+v, want {0 7}", outer.Span)
	}
	// Call result indexed: f(x)[0].
	withCall := mustParse(t, "f(x)[0]").Stmts[0].(*parser.IndexExpr)
	if _, ok := withCall.Base.(*parser.CallExpr); !ok {
		t.Fatalf("base type = %T, want *parser.CallExpr", withCall.Base)
	}
	// Literal indexed: [1, 2][0].
	litBase := mustParse(t, "[1, 2][0]").Stmts[0].(*parser.IndexExpr)
	if _, ok := litBase.Base.(*parser.ListLit); !ok {
		t.Fatalf("base type = %T, want *parser.ListLit", litBase.Base)
	}
	if litBase.Span != (lexer.Span{Start: 0, End: 9}) {
		t.Fatalf("span = %+v, want {0 9}", litBase.Span)
	}
	// String-key index on dict literal.
	strIdx := mustParse(t, `{"a": 1}["a"]`).Stmts[0].(*parser.IndexExpr)
	if _, ok := strIdx.Index.(*parser.StringLit); !ok {
		t.Fatalf("index type = %T, want *parser.StringLit", strIdx.Index)
	}
}

func TestParseDictBlockDisambiguation(t *testing.T) {
	// `{}` at statement level stays an empty Block (T1-T10 compat).
	if _, ok := mustParse(t, "{}").Stmts[0].(*parser.Block); !ok {
		t.Fatalf("stmt type = %T, want *parser.Block", mustParse(t, "{}").Stmts[0])
	}
	// `{"a"}` (no colon) is a Block with a string statement.
	block := mustParse(t, `{"a"}`).Stmts[0].(*parser.Block)
	if len(block.Stmts) != 1 {
		t.Fatalf("block stmts = %d, want 1", len(block.Stmts))
	}
	if _, ok := block.Stmts[0].(*parser.StringLit); !ok {
		t.Fatalf("block[0] type = %T, want *parser.StringLit", block.Stmts[0])
	}
	// `{"a": 1}` at statement level is a DictLit expression statement.
	if _, ok := mustParse(t, `{"a": 1}`).Stmts[0].(*parser.DictLit); !ok {
		t.Fatalf("stmt type = %T, want *parser.DictLit", mustParse(t, `{"a": 1}`).Stmts[0])
	}
}

func TestParseDictListErrors(t *testing.T) {
	tests := []struct {
		name     string
		src      string
		wantPart string
	}{
		{name: "non-string key", src: `{1: 2}`, wantPart: "dict"},
		{name: "bool key", src: `{true: 1}`, wantPart: "dict"},
		{name: "missing value", src: `{"a": }`, wantPart: "expected expression"},
		{name: "missing rbrace", src: `{"a": 1`, wantPart: "}"},
		{name: "missing rbracket", src: `[1, 2`, wantPart: "]"},
		{name: "missing index", src: `a[`, wantPart: "expression"},
		{name: "index missing close", src: `a[0`, wantPart: "]"},
		{name: "call on index", src: `a[0](1)`, wantPart: "identifier"},
		{name: "reserved key", src: `{load: 1}`, wantPart: "load"},
		{name: "list missing comma", src: `[1 2]`, wantPart: "]"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parser.Parse(tc.src)
			if err == nil {
				t.Fatalf("Parse(%q) = nil, want error", tc.src)
			}
			if !strings.Contains(err.Error(), tc.wantPart) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.wantPart)
			}
			var perr *parser.Error
			if !errors.As(err, &perr) {
				t.Fatalf("error type = %T, want *parser.Error", err)
			}
			if !strings.Contains(err.Error(), "offset") {
				t.Fatalf("error %q carries no position", err.Error())
			}
		})
	}
}
