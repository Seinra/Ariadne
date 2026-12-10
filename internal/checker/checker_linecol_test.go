package checker_test

import (
	"strings"
	"testing"

	"github.com/Seinra/ariadne/internal/checker"
	"github.com/Seinra/ariadne/internal/lexer"
	"github.com/Seinra/ariadne/internal/parser"
)

// T15: real line/column on multi-line programs is pinned by
// TestCheckMultiLineOffsetStaysExact and TestCheckMultiLineOffsetMatrix
// in checker_test.go (the T6 corpus, now with true lines): offsets
// and spans stay byte-exact, Line/Column resolve through prog.Source.
// What this file pins instead: the verification reads the parsed
// source (never another string), and the R2-002 registry validation.

// T15 RED: the verification uses the parsed source, not another
// string. Same program shape, different line breaks: the position
// follows prog.Source.
func TestCheckUsesParsedSource(t *testing.T) {
	prog := mustParse(t, "{\n\nzzz }")
	first := mustCheckErrorFor(t, prog)
	if first.Pos.Line != 3 {
		t.Fatalf("pos = %+v, want line 3 of the parsed source", first.Pos)
	}
	prog.Source = "{ zzz }"
	second := mustCheckErrorFor(t, prog)
	// Same span (offset 3), new source: line 1, byte column 4.
	if want := (lexer.Pos{Offset: 3, Line: 1, Column: 4}); second.Pos != want {
		t.Fatalf("pos = %+v, want %+v (follows prog.Source)", second.Pos, want)
	}
}

func mustCheckErrorFor(t *testing.T, prog *parser.Program) *checker.Error {
	t.Helper()
	err := checker.Check(prog, checker.Host{})
	if err == nil {
		t.Fatal("Check = nil, want *checker.Error")
	}
	checkErr, ok := err.(*checker.Error)
	if !ok {
		t.Fatalf("error type = %T, want *checker.Error", err)
	}
	return checkErr
}

// T15 RED: R2-002 — Check validates the host registry first, in
// sorted-key order. An interleaved optional-before-required split
// (a host bug, never a program fault) fails closed with a typed
// arity-mismatch naming the Sig and the offending params — before
// any program check runs.
func interleavedHost() checker.Host {
	return hostWithSigs(map[string]checker.Sig{
		"f": {Params: []checker.Param{
			{Name: "a", Type: checker.ValInt, Required: true},
			{Name: "b", Type: checker.ValStr, Required: false},
			{Name: "c", Type: checker.ValInt, Required: true},
		}},
	})
}

func TestCheckRejectsInterleavedRegistry(t *testing.T) {
	checkErr := mustCheckArityError(t, `f(1, "a", 2)`, interleavedHost())
	if !strings.Contains(checkErr.Msg, `"f"`) {
		t.Fatalf("msg = %q, want it to name the Sig", checkErr.Msg)
	}
	if !strings.Contains(checkErr.Msg, `"c"`) || !strings.Contains(checkErr.Msg, `"b"`) {
		t.Fatalf("msg = %q, want it to name the required param and the optional one", checkErr.Msg)
	}
}

func TestCheckRegistryValidationIsDeterministic(t *testing.T) {
	host := hostWithSigs(map[string]checker.Sig{
		"z": {Params: []checker.Param{
			{Name: "a", Type: checker.ValInt, Required: false},
			{Name: "b", Type: checker.ValInt, Required: true},
		}},
		"a": {Params: []checker.Param{
			{Name: "x", Type: checker.ValInt, Required: false},
			{Name: "y", Type: checker.ValInt, Required: true},
		}},
	})
	checkErr := mustCheckArityError(t, `1`, host)
	if !strings.Contains(checkErr.Msg, `"a"`) {
		t.Fatalf("msg = %q, want the alphabetically-first bad Sig", checkErr.Msg)
	}
	if strings.Contains(checkErr.Msg, `"z"`) {
		t.Fatalf("msg = %q, must not name the later Sig", checkErr.Msg)
	}
}

func TestCheckRegistryValidationPrecedesProgramCheck(t *testing.T) {
	// "bogus" alone would be undefined-name; the host bug wins.
	checkErr := mustCheckArityError(t, `bogus`, interleavedHost())
	if !strings.Contains(checkErr.Msg, `"f"`) {
		t.Fatalf("msg = %q, want the registry fault, not the program fault", checkErr.Msg)
	}
}

func TestCheckNilProgramRegistryValidation(t *testing.T) {
	if err := checker.Check(nil, checker.Host{}); err != nil {
		t.Fatalf("Check(nil, empty host) = %v, want nil", err)
	}
	if err := checker.Check(nil, interleavedHost()); err == nil {
		t.Fatal("Check(nil, bad registry) = nil, want fail-closed arity-mismatch")
	} else if checkErr, ok := err.(*checker.Error); !ok {
		t.Fatalf("error type = %T, want *checker.Error", err)
	} else if checkErr.Rule != checker.RuleArityMismatch {
		t.Fatalf("rule = %q, want %q", checkErr.Rule, checker.RuleArityMismatch)
	}
}
