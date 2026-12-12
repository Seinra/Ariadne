// Package ariadne is the public facade of the Ariadne language runtime.
//
// Every implementation lives under internal/ (lexer, parser, checker,
// runtime, budget, trace) and cannot be imported from another module.
// Import this package instead: it re-exports the smallest surface an
// embedder needs — Parse, Run, the host registry, the value types,
// ValueFromJSON, Budget/Tracker, WeaveSigs, LangVersion, and the five
// typed errors — with no semantic change. Wrappers return internal
// errors intact, so errors.As keeps working through this package.
//
// Version 0.1.1. Language stamp: LangVersion = "0.1.0".
package ariadne

import (
	"context"

	"github.com/Seinra/ariadne/internal/ary"
	"github.com/Seinra/ariadne/internal/budget"
	"github.com/Seinra/ariadne/internal/checker"
	"github.com/Seinra/ariadne/internal/lexer"
	"github.com/Seinra/ariadne/internal/parser"
	"github.com/Seinra/ariadne/internal/runtime"
	"github.com/Seinra/ariadne/internal/trace"
)

// LangVersion is the MVP language version stamp, shared with every trace.
const LangVersion = ary.LangVersion

// Program is a parsed Ariadne source: the checker and the runtime
// both consume it. Build it with Parse.
type Program = parser.Program

// Host is the single per-execution host description: Allow gates
// callees, Sigs carries static signatures, Impls carries runnable
// implementations. A zero Host is open-all with no signatures.
type Host = checker.Host

// Provider is one host-tool implementation behind a registry name.
type Provider = checker.Provider

// Sig is the static signature of one host function.
type Sig = checker.Sig

// Param is one named, typed host-function parameter.
type Param = checker.Param

// ParserParam is one `def` parameter in the parser AST: a name with
// an optional default expression.
type ParserParam = parser.Param

// FuncParam is one bound `def` parameter at runtime: the name plus
// its default value.
type FuncParam = runtime.FuncParam

// ValType is a static argument type in the host registry.
type ValType = checker.ValType

// Static value kinds carried by Sig parameters.
const (
	ValInt   = checker.ValInt
	ValStr   = checker.ValStr
	ValBool  = checker.ValBool
	ValNil   = checker.ValNil
	ValList  = checker.ValList
	ValDict  = checker.ValDict
	ValFloat = checker.ValFloat
	ValAny   = checker.ValAny
)

// Value is the host-seam data view: every runtime value implements
// it, so providers receive and return the concrete types below.
type Value = checker.Value

// Int is a 64-bit integer value.
type Int = runtime.Int

// String is a string value.
type String = runtime.String

// Bool is a boolean value.
type Bool = runtime.Bool

// Nil is the nil value.
type Nil = runtime.Nil

// List is an ordered value sequence.
type List = runtime.List

// Dict maps string keys to values.
type Dict = runtime.Dict

// Func is a user-defined function value.
type Func = runtime.Func

// LexerError is a lexer-level failure carrying position.
type LexerError = lexer.Error

// ParserError is a positioned parse failure.
type ParserError = parser.Error

// CheckerError is a positioned pre-flight rejection naming its rule.
type CheckerError = checker.Error

// RuntimeError is a typed evaluation refusal naming its rule.
type RuntimeError = runtime.Error

// BudgetError is a typed budget refusal naming its rule.
type BudgetError = budget.Error

// Result carries the run value plus its bounded emission.
type Result = runtime.Result

// Trace is the canonical citable execution artifact.
type Trace = trace.Trace

// Budget is the unified execution quota {Steps, Mem, Wall, Out}.
type Budget = budget.Budget

// Tracker spends one Budget node by node.
type Tracker = budget.Tracker

// Parse scans src and parses the token stream. Lexer faults come
// back as *LexerError, syntax faults as *ParserError, intact.
func Parse(src string) (*Program, error) {
	return parser.Parse(src)
}

// Run pre-flights prog with checker.Check under host, then evaluates
// it against limit. Pre-flight faults come back as *CheckerError,
// quota faults as *BudgetError, evaluation faults as *RuntimeError,
// intact — never wrapped, so errors.As keeps matching.
func Run(ctx context.Context, src string, prog *Program, host Host, limit Budget) (Result, Trace, error) {
	return runtime.Run(ctx, src, prog, host, limit)
}

// WeaveSigs returns the static signatures of the four chain-weave
// tools: domains, manifest, schema, execute. A fresh map every call.
func WeaveSigs() map[string]Sig {
	return checker.WeaveSigs()
}

// ValueFromJSON converts provider JSON without inventing precision:
// exact integrals in int64 range pass, fractional, out-of-range,
// malformed, oversize, and trailing-data payloads refuse with a
// typed *RuntimeError. The error returns intact for errors.As.
func ValueFromJSON(data []byte) (Value, error) {
	return runtime.ValueFromJSON(data)
}
