package parser_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/Seinra/ariadne/internal/lexer"
	"github.com/Seinra/ariadne/internal/parser"
)

// T17 R5 triangulate: def shapes parse (braces, optional colon,
// trailing commas, kwargs); header faults refuse positioned.
func TestSurfaceDefShapes(t *testing.T) {
	for _, src := range []string{
		`def f() { 1 }`,
		`def f(a) { a }`,
		`def f(a, b=2) { a }`,
		`def f(a, b=2,) { a }`,
		`def f() { }`,
		`def f(a): { a }`,
		`def f(a, b=2): { a }`,
		`{ def f(a) { a } f(1) }`,
		`def f(a) { a }
f(1)`,
		`f(1, b=2)`,
		`f(b=2, a=1)`,
		`f()`,
	} {
		t.Run(src, func(t *testing.T) {
			if _, err := parser.Parse(src); err != nil {
				t.Fatalf("Parse(%q) = %v, want nil", src, err)
			}
		})
	}
}

func TestSurfaceDefHeaderRefusals(t *testing.T) {
	for _, tc := range []struct{ name, src, want string }{
		{"missing name", `def (a) { 1 }`, "function name"},
		{"missing paren", `def f { 1 }`, `"("`},
		{"missing body", `def f(a)`, `"{"`},
		{"required after default", `def f(a=1, b) { a }`, "required parameter"},
		{"reserved name", `def load(a) { a }`, "reserved"},
		{"reserved param", `def f(load) { 1 }`, "reserved"},
		{"positional after kwarg", `f(1, b=2, 3)`, "positional"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parser.Parse(tc.src)
			if err == nil {
				t.Fatalf("Parse(%q) = nil, want positioned error", tc.src)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse(%q) error %q does not name %q", tc.src, err.Error(), tc.want)
			}
			var perr *parser.Error
			if !errors.As(err, &perr) {
				t.Fatalf("Parse(%q) error type = %T, want *parser.Error", tc.src, err)
			}
			if perr.Pos.Offset < 0 || (perr.Span.End < perr.Span.Start) {
				t.Fatalf("Parse(%q) carries no position/span: %+v", tc.src, perr)
			}
		})
	}
}

func TestSurfaceDefKwargShape(t *testing.T) {
	prog, err := parser.Parse(`f(a=1, b=2)`)
	if err != nil {
		t.Fatalf("Parse kwargs: %v", err)
	}
	call, ok := prog.Stmts[0].(*parser.CallExpr)
	if !ok {
		t.Fatalf("stmt = %T, want *parser.CallExpr", prog.Stmts[0])
	}
	if len(call.Args) != 0 || len(call.Kwargs) != 2 {
		t.Fatalf("call has %d args %d kwargs, want 0+2", len(call.Args), len(call.Kwargs))
	}
	if call.Kwargs[0].Name.Name != "a" || call.Kwargs[1].Name.Name != "b" {
		t.Fatalf("kwarg names = %q %q, want a b", call.Kwargs[0].Name.Name, call.Kwargs[1].Name.Name)
	}
	var _ lexer.Span = call.Kwargs[0].Span
}

// JD-B-004 RED: duplicate parameter names refuse positioned with the
// named `def` rule — never silent shadowing.
func TestSurfaceDefDuplicateParams(t *testing.T) {
	for _, tc := range []struct{ name, src, want string }{
		{"plain duplicate", `def f(a, a) { a }`, `duplicate parameter "a"`},
		{"duplicate with default", `def f(a=1, a=2) { a }`, `duplicate parameter "a"`},
		{"duplicate third", `def f(a, b=1, a) { a }`, `duplicate parameter "a"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parser.Parse(tc.src)
			if err == nil {
				t.Fatalf("Parse(%q) = nil, want positioned duplicate-parameter refusal", tc.src)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse(%q) error %q does not name %q", tc.src, err.Error(), tc.want)
			}
			if !strings.Contains(err.Error(), "(rule: def)") {
				t.Fatalf("Parse(%q) error %q names no rule", tc.src, err.Error())
			}
			var perr *parser.Error
			if !errors.As(err, &perr) {
				t.Fatalf("Parse(%q) error type = %T, want *parser.Error", tc.src, err)
			}
			if perr.Pos.Offset < 0 || (perr.Span.End < perr.Span.Start) {
				t.Fatalf("Parse(%q) carries no position/span: %+v", tc.src, perr)
			}
		})
	}
}
