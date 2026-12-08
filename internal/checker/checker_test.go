package checker_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/Seinra/ariadne/internal/checker"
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

func mustCheckError(t *testing.T, src string, allow func(name string) bool) *checker.Error {
	t.Helper()
	prog := mustParse(t, src)
	err := checker.Check(prog, allow)
	if err == nil {
		t.Fatalf("Check(%q) = nil, want *checker.Error", src)
	}
	var checkErr *checker.Error
	if !errors.As(err, &checkErr) {
		t.Fatalf("Check(%q) error type = %T, want *checker.Error", src, err)
	}
	return checkErr
}

func allowAll(string) bool { return true }

func denyAll(string) bool { return false }

func TestCheckRejectsUnboundIdent(t *testing.T) {
	checkErr := mustCheckError(t, "x", allowAll)
	if checkErr.Rule != checker.RuleUndefinedName {
		t.Fatalf("rule = %q, want %q", checkErr.Rule, checker.RuleUndefinedName)
	}
	if checkErr.Span != (lexer.Span{Start: 0, End: 1}) {
		t.Fatalf("span = %+v, want {0 1}", checkErr.Span)
	}
	if checkErr.Pos != (lexer.Pos{Offset: 0, Line: 1, Column: 1}) {
		t.Fatalf("pos = %+v, want {0 1 1}", checkErr.Pos)
	}
}

func TestCheckRejectsUnboundIdentInCallArg(t *testing.T) {
	checkErr := mustCheckError(t, "f(1, x)", allowAll)
	if checkErr.Rule != checker.RuleUndefinedName {
		t.Fatalf("rule = %q, want %q", checkErr.Rule, checker.RuleUndefinedName)
	}
	if checkErr.Span != (lexer.Span{Start: 5, End: 6}) {
		t.Fatalf("span = %+v, want {5 6}", checkErr.Span)
	}
	if checkErr.Pos != (lexer.Pos{Offset: 5, Line: 1, Column: 6}) {
		t.Fatalf("pos = %+v, want {5 1 6}", checkErr.Pos)
	}
}

func TestCheckRejectsUnlistedCallee(t *testing.T) {
	checkErr := mustCheckError(t, "f(1)", denyAll)
	if checkErr.Rule != checker.RuleUnboundCallable {
		t.Fatalf("rule = %q, want %q", checkErr.Rule, checker.RuleUnboundCallable)
	}
	if checkErr.Span != (lexer.Span{Start: 0, End: 1}) {
		t.Fatalf("span = %+v, want {0 1}", checkErr.Span)
	}
	if checkErr.Pos != (lexer.Pos{Offset: 0, Line: 1, Column: 1}) {
		t.Fatalf("pos = %+v, want {0 1 1}", checkErr.Pos)
	}
	if !strings.Contains(checkErr.Msg, "f") {
		t.Fatalf("msg = %q, want it to name the tool %q", checkErr.Msg, "f")
	}
}

func TestCheckNilAllowMeansAllowAll(t *testing.T) {
	prog := mustParse(t, "f(1)")
	if err := checker.Check(prog, nil); err != nil {
		t.Fatalf("Check with nil allow = %v, want nil", err)
	}
}

func TestCheckCalleeBeforeArgScope(t *testing.T) {
	// Both the callee and the arg fail; the callee reports first
	// because the Func span precedes the args in source order.
	checkErr := mustCheckError(t, "f(x)", denyAll)
	if checkErr.Rule != checker.RuleUnboundCallable {
		t.Fatalf("rule = %q, want %q", checkErr.Rule, checker.RuleUnboundCallable)
	}
	if checkErr.Span != (lexer.Span{Start: 0, End: 1}) {
		t.Fatalf("span = %+v, want {0 1}", checkErr.Span)
	}
}

func TestCheckForIterVarOutsideBodyIsOutOfScope(t *testing.T) {
	checkErr := mustCheckError(t, "{ for x in 1 { x } x }", nil)
	if checkErr.Rule != checker.RuleOutOfScope {
		t.Fatalf("rule = %q, want %q", checkErr.Rule, checker.RuleOutOfScope)
	}
	if checkErr.Span != (lexer.Span{Start: 19, End: 20}) {
		t.Fatalf("span = %+v, want {19 20}", checkErr.Span)
	}
	if checkErr.Pos != (lexer.Pos{Offset: 19, Line: 1, Column: 20}) {
		t.Fatalf("pos = %+v, want {19 1 20}", checkErr.Pos)
	}
}

func TestCheckForShadowingOuterBindingIsPositionedError(t *testing.T) {
	checkErr := mustCheckError(t, "{ for x in 1 { for x in 2 { x } } }", nil)
	if checkErr.Rule != checker.RuleOutOfScope {
		t.Fatalf("rule = %q, want %q", checkErr.Rule, checker.RuleOutOfScope)
	}
	if checkErr.Span != (lexer.Span{Start: 19, End: 20}) {
		t.Fatalf("span = %+v, want {19 20}", checkErr.Span)
	}
	if checkErr.Pos != (lexer.Pos{Offset: 19, Line: 1, Column: 20}) {
		t.Fatalf("pos = %+v, want {19 1 20}", checkErr.Pos)
	}
}

func TestCheckAcceptsWellScopedPrograms(t *testing.T) {
	tests := []struct {
		name string
		src  string
	}{
		{name: "int literal needs no binding", src: "1"},
		{name: "string literal needs no binding", src: `"hi"`},
		{name: "bool literal needs no binding", src: "true"},
		{name: "nil literal needs no binding", src: "nil"},
		{name: "allowed callee with literal arg", src: "f(1)"},
		{name: "iter var visible in body", src: "{ for x in 1 { x } }"},
		{name: "iter var visible in nested body statement", src: "{ for x in 1 { if x { 1 } } }"},
		{name: "sequential reuse after scope exit", src: "{ for x in 1 { x } for x in 2 { x } }"},
		{name: "inner iter sees outer var", src: "{ for x in 1 { for y in x { y } } }"},
		{name: "unary over bound var", src: "{ for x in 1 { !x } }"},
		{name: "binary over bound vars", src: "{ for x in 1 { for y in 2 { x + y } } }"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			prog := mustParse(t, tc.src)
			if err := checker.Check(prog, nil); err != nil {
				t.Fatalf("Check(%q) = %v, want nil", tc.src, err)
			}
		})
	}
}

func TestCheckIfCondUnboundPinsFirstUse(t *testing.T) {
	checkErr := mustCheckError(t, "if x { 1 }", nil)
	if checkErr.Rule != checker.RuleUndefinedName {
		t.Fatalf("rule = %q, want %q", checkErr.Rule, checker.RuleUndefinedName)
	}
	if checkErr.Span != (lexer.Span{Start: 3, End: 4}) {
		t.Fatalf("span = %+v, want {3 4}", checkErr.Span)
	}
	if checkErr.Pos != (lexer.Pos{Offset: 3, Line: 1, Column: 4}) {
		t.Fatalf("pos = %+v, want {3 1 4}", checkErr.Pos)
	}
}

func TestCheckMultiLineOffsetStaysExact(t *testing.T) {
	// Offset/Span stay exact on multi-line input even though Pos
	// projects Line 1 (single-line projection, documented).
	checkErr := mustCheckError(t, "{\nfor x in 1 { x }\nx }", nil)
	if checkErr.Rule != checker.RuleOutOfScope {
		t.Fatalf("rule = %q, want %q", checkErr.Rule, checker.RuleOutOfScope)
	}
	if checkErr.Pos.Offset != checkErr.Span.Start {
		t.Fatalf("offset %d != span start %d", checkErr.Pos.Offset, checkErr.Span.Start)
	}
	if checkErr.Span.Start != 19 {
		t.Fatalf("span start = %d, want 19", checkErr.Span.Start)
	}
}

func TestCheckFirstFaultInSourceOrder(t *testing.T) {
	checkErr := mustCheckError(t, "{ y z }", nil)
	if checkErr.Rule != checker.RuleUndefinedName {
		t.Fatalf("rule = %q, want %q", checkErr.Rule, checker.RuleUndefinedName)
	}
	if checkErr.Span != (lexer.Span{Start: 2, End: 3}) {
		t.Fatalf("span = %+v, want {2 3}", checkErr.Span)
	}
}

func TestCheckForIterCheckedBeforeBinding(t *testing.T) {
	// R3-001: Iter evaluates before the binding takes effect, so a
	// self-reference resolves against the enclosing scope.
	checkErr := mustCheckError(t, "{ for x in x { x } }", nil)
	if checkErr.Rule != checker.RuleUndefinedName {
		t.Fatalf("rule = %q, want %q", checkErr.Rule, checker.RuleUndefinedName)
	}
	if checkErr.Span != (lexer.Span{Start: 11, End: 12}) {
		t.Fatalf("span = %+v, want {11 12}", checkErr.Span)
	}
	if checkErr.Pos != (lexer.Pos{Offset: 11, Line: 1, Column: 12}) {
		t.Fatalf("pos = %+v, want {11 1 12}", checkErr.Pos)
	}
}
