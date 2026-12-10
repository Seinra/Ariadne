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
	err := checker.Check(prog, checker.Host{Allow: allow})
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
			if err := checker.Check(prog, checker.Host{}); err != nil {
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
	// Offset/Span stay exact on multi-line input, and Pos now
	// resolves the real line through the parsed source (T15).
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
	if want := (lexer.Pos{Offset: 19, Line: 3, Column: 1}); checkErr.Pos != want {
		t.Fatalf("pos = %+v, want %+v (real line through the parsed source)", checkErr.Pos, want)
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

func TestCheckMultiLineOffsetMatrix(t *testing.T) {
	// S3 hostile newlines: Span/Offset stay byte-exact while Pos
	// resolves the real line and byte column (T15: no more
	// single-line projection).
	tests := []struct {
		name      string
		src       string
		wantStart int
		wantLine  int
		wantCol   int
	}{
		{name: "crlf pair keeps trailing offset exact", src: "{\r\nfor x in 1 { x }\r\nx }", wantStart: 21, wantLine: 3, wantCol: 1},
		{name: "lf with tab before trailing use", src: "{\nfor x in 1 { x }\n\tx }", wantStart: 20, wantLine: 3, wantCol: 2},
		{name: "tabs on both lines shift trailing use", src: "{\n\tfor x in 1 { x }\n\t\tx }", wantStart: 22, wantLine: 3, wantCol: 3},
		{name: "leading spaces shift trailing use", src: "{  \n  for x in 1 { x }\n  x }", wantStart: 25, wantLine: 3, wantCol: 3},
		{name: "lone cr keeps trailing offset exact", src: "{\rfor x in 1 { x }\rx }", wantStart: 19, wantLine: 3, wantCol: 1},
	}
	if len(tests) == 0 {
		t.Fatal("multi-line matrix is empty")
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			checkErr := mustCheckError(t, tc.src, nil)
			if checkErr.Rule != checker.RuleOutOfScope {
				t.Fatalf("rule = %q, want %q", checkErr.Rule, checker.RuleOutOfScope)
			}
			wantSpan := lexer.Span{Start: tc.wantStart, End: tc.wantStart + 1}
			if checkErr.Span != wantSpan {
				t.Fatalf("span = %+v, want %+v", checkErr.Span, wantSpan)
			}
			if checkErr.Pos.Offset != tc.wantStart {
				t.Fatalf("offset = %d, want %d", checkErr.Pos.Offset, tc.wantStart)
			}
			if checkErr.Pos.Offset != checkErr.Span.Start {
				t.Fatalf("offset %d != span start %d", checkErr.Pos.Offset, checkErr.Span.Start)
			}
			wantPos := lexer.Pos{Offset: tc.wantStart, Line: tc.wantLine, Column: tc.wantCol}
			if checkErr.Pos != wantPos {
				t.Fatalf("pos = %+v, want %+v (real line, byte column)", checkErr.Pos, wantPos)
			}
		})
	}
}

func TestCheckForNestingRejects(t *testing.T) {
	tests := []struct {
		name      string
		src       string
		wantRule  string
		wantStart int
	}{
		{name: "depth three shadows live outer", src: "{ for a in 1 { for b in 2 { for a in 3 { a } } } }", wantRule: checker.RuleOutOfScope, wantStart: 32},
		{name: "middle iter sees outer then inner shadows", src: "{ for x in 1 { for y in x { for x in 2 { x } } } }", wantRule: checker.RuleOutOfScope, wantStart: 32},
		{name: "use after scope exit is out of scope", src: "{ for x in 1 { x } for y in x { y } }", wantRule: checker.RuleOutOfScope, wantStart: 28},
	}
	if len(tests) == 0 {
		t.Fatal("nesting reject matrix is empty")
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			checkErr := mustCheckError(t, tc.src, nil)
			if checkErr.Rule != tc.wantRule {
				t.Fatalf("rule = %q, want %q", checkErr.Rule, tc.wantRule)
			}
			wantSpan := lexer.Span{Start: tc.wantStart, End: tc.wantStart + 1}
			if checkErr.Span != wantSpan {
				t.Fatalf("span = %+v, want %+v", checkErr.Span, wantSpan)
			}
			wantPos := lexer.Pos{Offset: tc.wantStart, Line: 1, Column: tc.wantStart + 1}
			if checkErr.Pos != wantPos {
				t.Fatalf("pos = %+v, want %+v", checkErr.Pos, wantPos)
			}
		})
	}
}

func TestCheckForNestingAccepts(t *testing.T) {
	tests := []struct {
		name string
		src  string
	}{
		{name: "chain of three sees outer iters", src: "{ for a in 1 { for b in a { for c in b { c } } } }"},
		{name: "sibling reuse after exit inside live outer", src: "{ for x in 1 { for y in 2 { y } for y in 3 { y } } }"},
		{name: "inner body still sees outer binding", src: "{ for x in 1 { for y in x { x } } }"},
	}
	if len(tests) == 0 {
		t.Fatal("nesting accept matrix is empty")
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			prog := mustParse(t, tc.src)
			if err := checker.Check(prog, checker.Host{}); err != nil {
				t.Fatalf("Check(%q) = %v, want nil", tc.src, err)
			}
		})
	}
}

func TestCheckFirstFaultOrderMatrix(t *testing.T) {
	tests := []struct {
		name      string
		src       string
		allow     func(string) bool
		wantRule  string
		wantStart int
	}{
		{name: "if cond before then branch", src: "if y { z }", allow: nil, wantRule: checker.RuleUndefinedName, wantStart: 3},
		{name: "if then before else with bound cond", src: "{ for a in 1 { if a { y } else { z } } }", allow: nil, wantRule: checker.RuleUndefinedName, wantStart: 22},
		{name: "binary left before right", src: "y + z", allow: nil, wantRule: checker.RuleUndefinedName, wantStart: 0},
		{name: "for iter before body", src: "{ for x in y { z } }", allow: nil, wantRule: checker.RuleUndefinedName, wantStart: 11},
		{name: "call first arg before second", src: "f(y, z)", allow: allowAll, wantRule: checker.RuleUndefinedName, wantStart: 2},
		{name: "callee before args with two args", src: "f(y, z)", allow: denyAll, wantRule: checker.RuleUnboundCallable, wantStart: 0},
	}
	if len(tests) == 0 {
		t.Fatal("first-fault matrix is empty")
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			checkErr := mustCheckError(t, tc.src, tc.allow)
			if checkErr.Rule != tc.wantRule {
				t.Fatalf("rule = %q, want %q", checkErr.Rule, tc.wantRule)
			}
			wantSpan := lexer.Span{Start: tc.wantStart, End: tc.wantStart + 1}
			if checkErr.Span != wantSpan {
				t.Fatalf("span = %+v, want %+v", checkErr.Span, wantSpan)
			}
			wantPos := lexer.Pos{Offset: tc.wantStart, Line: 1, Column: tc.wantStart + 1}
			if checkErr.Pos != wantPos {
				t.Fatalf("pos = %+v, want %+v", checkErr.Pos, wantPos)
			}
		})
	}
}

func TestCheckReservedRejectedByParser(t *testing.T) {
	// Reserved words never reach the checker: the parser rejects them
	// first with a positioned word-specific error (S3).
	tests := []struct {
		name     string
		src      string
		wantWord string
	}{
		{name: "top level for rejected", src: "for x in 1 { x }", wantWord: "for"},
		{name: "load call rejected", src: "load(1)", wantWord: "load"},
		{name: "def bare rejected", src: "def", wantWord: "def"},
		{name: "spawn bare rejected", src: "spawn", wantWord: "spawn"},
		{name: "for binding reserved rejected", src: "{ for load in 1 { 1 } }", wantWord: "load"},
		{name: "reserved in binary rejected", src: "1 + spawn", wantWord: "spawn"},
	}
	if len(tests) == 0 {
		t.Fatal("reserved matrix is empty")
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parser.Parse(tc.src)
			if err == nil {
				t.Fatalf("Parse(%q) = nil, want reserved rejection", tc.src)
			}
			var parseErr *parser.Error
			if !errors.As(err, &parseErr) {
				t.Fatalf("Parse(%q) error type = %T, want *parser.Error", tc.src, err)
			}
			if !strings.Contains(err.Error(), tc.wantWord) {
				t.Fatalf("error = %q, want it to name %q", err.Error(), tc.wantWord)
			}
		})
	}
}
