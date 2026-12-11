package runtime

import (
	"context"
	"testing"

	"github.com/Seinra/ariadne/internal/budget"
	"github.com/Seinra/ariadne/internal/lexer"
	"github.com/Seinra/ariadne/internal/parser"
)

// JD-B-003 RED: `def`-call shape faults refuse with arity-mismatch in
// eval, mirroring prevuelo (matchDefCall) — never type-error. These
// arms are interior defense (Check rejects first through Run), so the
// pin drives evalFuncCall directly like the decode parity pin does.
func defCallMachine() *machine {
	owned := &machine{
		ctx:     context.Background(),
		tracker: budget.New(budget.Budget{Steps: 1000, Mem: 1 << 20}, ""),
		top:     &frame{vars: map[string]Value{}},
		lines:   lexer.NewLineTable(""),
	}
	owned.cur = owned.top
	return owned
}

func intArg(raw string) *parser.IntLit {
	return &parser.IntLit{Value: raw}
}

func TestEvalFuncCallTooManyIsArityMismatch(t *testing.T) {
	owned := defCallMachine()
	fn := Func{Params: []FuncParam{{Name: "a"}}}
	call := &parser.CallExpr{
		Func: &parser.Ident{Name: "f"},
		Args: []parser.Expr{intArg("1"), intArg("2")},
	}
	_, err := owned.evalFuncCall(call, fn)
	if err == nil {
		t.Fatalf("evalFuncCall(2 args, 1 param) = nil, want arity-mismatch")
	}
	if ruleOfArity(err) != "arity-mismatch" {
		t.Fatalf("rule = %q, want arity-mismatch (err: %v)", ruleOfArity(err), err)
	}
}

func TestEvalFuncCallMissingRequiredIsArityMismatch(t *testing.T) {
	owned := defCallMachine()
	fn := Func{Params: []FuncParam{{Name: "a"}, {Name: "b", Default: Int(1), HasDefault: true}}}
	call := &parser.CallExpr{Func: &parser.Ident{Name: "f"}}
	_, err := owned.evalFuncCall(call, fn)
	if err == nil {
		t.Fatalf("evalFuncCall(0 args, 1 required) = nil, want arity-mismatch")
	}
	if ruleOfArity(err) != "arity-mismatch" {
		t.Fatalf("rule = %q, want arity-mismatch (err: %v)", ruleOfArity(err), err)
	}
}

// Name faults are NOT arity: unknown/duplicate keywords stay
// type-error in eval, mirroring prevuelo (matchDefCall) exactly.
func TestEvalFuncCallNameFaultsStayTypeError(t *testing.T) {
	owned := defCallMachine()
	fn := Func{Params: []FuncParam{{Name: "a"}}}
	unknown := &parser.CallExpr{
		Func:   &parser.Ident{Name: "f"},
		Kwargs: []*parser.KwArg{{Name: &parser.Ident{Name: "zz"}, Value: intArg("1")}},
	}
	if _, err := owned.evalFuncCall(unknown, fn); ruleOfArity(err) != "type-error" {
		t.Fatalf("unknown-kwarg rule = %q, want type-error (err: %v)", ruleOfArity(err), err)
	}
	duplicate := &parser.CallExpr{
		Func:   &parser.Ident{Name: "f"},
		Args:   []parser.Expr{intArg("1")},
		Kwargs: []*parser.KwArg{{Name: &parser.Ident{Name: "a"}, Value: intArg("2")}},
	}
	if _, err := owned.evalFuncCall(duplicate, fn); ruleOfArity(err) != "type-error" {
		t.Fatalf("duplicate-arg rule = %q, want type-error (err: %v)", ruleOfArity(err), err)
	}
}
