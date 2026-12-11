// Package runtime is the T7 tree-walking evaluator over checked ASTs
// (S1,S6): it runs programs that passed checker.Check, spending one
// budget step per evaluated AST node and honoring context cancellation
// as the wall-clock bound. Calls resolve only through the host Allow
// hook the checker uses (a nil Allow opens all, mirroring Check); a denied
// callee fails closed with rule unbound-callable. The single builtin
// print appends its rendered argument to the output sink and yields
// nil — no registry, no variadics, exactly one argument.
//
// Values are the T7 minimum: 64-bit ints, strings, bools, and nil,
// plus arithmetic, comparisons, && || ! and unary -. An if condition
// must be strictly bool (anything else is rule condition-not-bool),
// and for iterates ints as the range 0..n-1 (n<=0 runs zero times;
// any non-int iterable is rule not-iterable).
//
// Block and Program values are their last statement value (nil when
// empty); a for value is its last body value (nil when it never runs);
// an allowed call evaluates its args left to right, then dispatches
// through the host registry (S5-exec): a registered implementation
// runs synchronously and yields its value; a known tool with no
// implementation fails closed (rule host-failure, never silent nil).
// Binary && and ||
// short-circuit like Go: the skipped side costs no steps. Steps,
// Mem, and Out are all enforced (precedence: cancel > mem > steps >
// out): Out is charged exactly once per Run, post-eval, with the
// total emission bytes (prints plus rendered final value, no
// separators), then the emission is bounded by the Tijera 16 KiB cap
// with the verbatim Astrin marker and its authoritative flag.
//
// Every failure is a typed *Error naming its rule (S4 shape); budget
// refusals (*budget.Error, including rule out-exceeded) and
// pre-flight rejections (*checker.Error) pass through unchanged, so
// Run surfaces exactly one typed error per cause, distinguishable
// with errors.As.
//
// Only the standard library is used.
package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Seinra/ariadne/internal/budget"
	"github.com/Seinra/ariadne/internal/checker"
	"github.com/Seinra/ariadne/internal/lexer"
	"github.com/Seinra/ariadne/internal/parser"
	"github.com/Seinra/ariadne/internal/trace"
)

// Rule names carried by Error.Rule (S4 shape).
const (
	RuleUnboundCallable = "unbound-callable"
	RuleArityMismatch   = "arity-mismatch"
	RuleNotIterable     = "not-iterable"
	RuleCondNotBool     = "condition-not-bool"
	RuleTypeError       = "type-error"
	RuleDivByZero       = "division-by-zero"
	RuleIntOutOfRange   = "int-out-of-range"
	RuleUnsupportedNode = "unsupported-node"
	RuleUndefinedName   = "undefined-name"
	// RuleHostFailure is the T18 host-fault refusal (S4): the same
	// rule Check uses — dispatch raises it for a missing or failing
	// implementation, naming the tool plus the cause, never the
	// inputs. Kept literal-equal to checker.RuleHostFailure (pinned
	// by TestRuleHostFailureParity): one rule in both phases.
	RuleHostFailure = "host-failure"
)

// Error is a typed evaluation refusal naming its rule (S4 shape).
type Error struct {
	Rule string
	Msg  string
	Pos  lexer.Pos
	Span lexer.Span
}

// Error implements error.
func (e *Error) Error() string {
	return fmt.Sprintf("runtime: %s at line %d column %d (offset %d) (rule: %s)",
		e.Msg, e.Pos.Line, e.Pos.Column, e.Pos.Offset, e.Rule)
}

// spanPos-free zone: positions resolve through the machine table
// (state.fail) or the passed table (renderValue) — the single
// shared lexer.LineTable both converge to, never a local projection.

// printBuiltin is the single output builtin (T9): print(arg) appends
// the rendered argument to the sink and yields nil. It is one name,
// not a registry — general host-function dispatch waits for S5
// post-MVP and is untouched here.
const printBuiltin = "print"

// lenBuiltin is the second and last builtin (T11, S2): len(x) yields
// the element count of a list, the byte length of a string, or the
// key count of a dict. Like print it is one name gated by the same
// allow hook (deny → unbound-callable) with arity/type owned by the
// runtime (gap L19, vigente): exactly 1 argument, anything else is a
// positioned type-error naming len. No registry, no comprehensions.
const lenBuiltin = "len"

// rangeBuiltin is the third builtin (T17, S2): range(stop) /
// range(start, stop) / range(start, stop, step) builds the
// Starlark-style integer list. Like print/len it is gated by the same
// allow hook (deny → unbound-callable) with arity 1..3 and int
// operands owned by the runtime. No registry, no dispatch.
const rangeBuiltin = "range"

// TijeraLimit caps any Run emission (16 KiB, bytes). Verbatim Astrin
// piso (internal/weave/router.go:13): the same bound the direct path carries,
// so Ariadne output never exceeds what Astrin can quote.
const TijeraLimit = 16 * 1024

// TijeraMarker marks truncation; ASCII so the byte cap stays exact.
// Derived from TijeraLimit so the text can never drift from the cap.
// Consumers must read Result.Truncated, never sniff for this marker.
var TijeraMarker = "...[tijera: truncated at " + strconv.Itoa(TijeraLimit) + " bytes]"

// Bound enforces the tijera cap: content at or under the limit passes
// through untouched; anything larger keeps the first TijeraLimit bytes
// minus the marker (backed off to a rune boundary) plus the marker, so
// the emitted total never exceeds the cap. The flag is authoritative —
// callers copy it into Result.Truncated, never silent.
func Bound(content string) (string, bool) {
	if len(content) <= TijeraLimit {
		return content, false
	}
	// The marker counts inside the cap: emitted bytes never exceed
	// TijeraLimit. Back off to a rune boundary so the cut never
	// splits a multibyte character.
	cut := TijeraLimit - len(TijeraMarker)
	for cut > 0 && !utf8.RuneStart(content[cut]) {
		cut--
	}
	return content[:cut] + TijeraMarker, true
}

// Result is the T9 emission: the program value plus its bounded
// output. Output carries the Tijera-bounded emission (prints in
// order, then the rendered final value); Truncated reports whether
// Bound cut it. The full emission bytes — before the Tijera cut —
// are what the Out quota charges.
type Result struct {
	Value     Value
	Output    string
	Truncated bool
}

// renderValue renders a value to its canonical output form: ints as
// decimal, bools as true/false, nil as nil, strings raw (no quotes).
// T11 compounds (S2): lists render space-joined in order (`[1 2]`,
// `[]` empty); dicts render `{"k": v}` pairs joined with ", "
// with keys sorted (determinism) and quoted via strconv.Quote
// (`{}` empty, `{"a": 1}` single). Nested values recurse.
func renderValue(value Value, lines lexer.LineTable, span lexer.Span) (string, error) {
	switch typed := value.(type) {
	case Int:
		return strconv.FormatInt(int64(typed), 10), nil
	case Bool:
		if bool(typed) {
			return "true", nil
		}
		return "false", nil
	case Nil:
		return "nil", nil
	case String:
		return string(typed), nil
	case List:
		parts := make([]string, len(typed))
		for idx, elem := range typed {
			rendered, err := renderValue(elem, lines, span)
			if err != nil {
				return "", err
			}
			parts[idx] = rendered
		}
		return "[" + strings.Join(parts, " ") + "]", nil
	case Dict:
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, key := range keys {
			rendered, err := renderValue(typed[key], lines, span)
			if err != nil {
				return "", err
			}
			parts = append(parts, strconv.Quote(key)+": "+rendered)
		}
		return "{" + strings.Join(parts, ", ") + "}", nil
	case Func:
		// Functions are call-only values (T17): a program whose
		// value is a function refuses at emission with the same
		// type-error shape as every other render fault.
		return "", &Error{Rule: RuleTypeError,
			Msg:  fmt.Sprintf("cannot render function value (rule: %s)", RuleTypeError),
			Pos:  lines.Resolve(span.Start),
			Span: span,
		}
	default:
		// Unreachable today: every Value kind the language builds
		// has an explicit case above. A future kind that reaches
		// here fails closed instead of silently rendering
		// "unknown", forcing its author to add the case.
		return "", &Error{Rule: RuleTypeError,
			Msg:  fmt.Sprintf("cannot render value of unhandled type (rule: %s)", RuleTypeError),
			Pos:  lines.Resolve(span.Start),
			Span: span,
		}
	}
}

// Value is a runtime value: Int, String, Bool, Nil (T7) plus List
// and Dict (T11, S2). Compounds are immutable by construction — the
// language has no mutation, literals build fresh trees — so cycles
// are impossible and == is deterministic. Every value also
// implements checker.Value through HostValue (T18, S5): the seam
// contract for host dispatch.
type Value interface {
	valueNode()
	HostValue()
}

// Int is a 64-bit integer value.
type Int int64

func (Int) valueNode() {}

// String is a string value.
type String string

func (String) valueNode() {}

// Bool is a boolean value.
type Bool bool

func (Bool) valueNode() {}

// FuncParam is one bound `def` parameter (T17): the name plus its
// default value (evaluated once, at definition time, in the defining
// scope). HasDefault false marks a required parameter.
type FuncParam struct {
	Name       string
	Default    Value
	HasDefault bool
}

// Func is a user-defined function value (T17, S2): parameters with
// defaults, the body Block, and the defining scope as closure — so
// recursion and nested definitions resolve through the same chain
// that bound the name. Functions are call-only values: rendering
// one refuses with rule type-error. ID is the definition-event
// identity (minted per `def` execution): copies of one binding
// compare equal, distinct definitions never do — `==` on functions
// is identity, never a refusal.
type Func struct {
	Params  []FuncParam
	Body    *parser.Block
	Closure *frame
	ID      uint64
}

func (Func) valueNode() {}

// Nil is the nil value.
type Nil struct{}

func (Nil) valueNode() {}

// List is an ordered value sequence (T11, S2).
type List []Value

func (List) valueNode() {}

// Dict maps string keys to values (T11, S2; Astrin str-keys
// precedent: keys are strings only).
type Dict map[string]Value

func (Dict) valueNode() {}

// HostValue markers: every runtime value crosses the host seam as a
// checker.Value (T18, S5) — data only, never handles. The marker is
// the seam contract: providers receive and return these concrete
// types, and dispatch refuses anything else.
func (Int) HostValue()    {}
func (String) HostValue() {}
func (Bool) HostValue()   {}
func (Nil) HostValue()    {}
func (List) HostValue()   {}
func (Dict) HostValue()   {}
func (Func) HostValue()   {}

// typeName reports the runtime type of a value for diagnostics
// (T7 scalars plus T11 List/Dict).
func typeName(value Value) string {
	switch value.(type) {
	case Int:
		return "int"
	case String:
		return "string"
	case Bool:
		return "bool"
	case Nil:
		return "nil"
	case List:
		return "list"
	case Dict:
		return "dict"
	case Func:
		return "function"
	default:
		return "unknown"
	}
}

// machine holds the per-Run evaluation state: the quota tracker,
// the host Allow gate, the live for-bindings, and the print sink (prints
// accumulate rendered args in order; the emission joins them with the
// rendered final value). lines is the shared table over the Run src:
// every fault resolves through it. Evaluation is single-threaded by
// construction; the machine is never shared.
// frame is one lexical scope (T17): the top frame holds globals,
// each call pushes a child whose parent is the defining scope
// (closures capture it). Assignment always writes the current frame
// (Starlark local); lookup walks outward. For bodies and blocks share
// the current frame — no scope of their own.
type frame struct {
	parent *frame
	vars   map[string]Value
}

// lookup resolves a name outward from the current frame.
func (state *machine) lookup(name string) (Value, bool) {
	for scope := state.cur; scope != nil; scope = scope.parent {
		if value, ok := scope.vars[name]; ok {
			return value, true
		}
	}
	return nil, false
}

type machine struct {
	ctx     context.Context
	tracker *budget.Tracker
	allow   func(string) bool
	impls   map[string]checker.Provider
	sigs    map[string]checker.Sig
	top     *frame
	cur     *frame
	prints  []string
	lines   lexer.LineTable
	funcSeq uint64
}

// fail builds a positioned evaluation refusal through the machine
// table: the single convergence point for runtime faults (budget
// refusals already carry their own positions from the Tracker).
func (state *machine) fail(rule, msg string, span lexer.Span) *Error {
	return &Error{Rule: rule, Msg: msg, Pos: state.lines.Resolve(span.Start), Span: span}
}

// memCostOf returns the fixed charge for entering node: the value
// bytes a leaf materializes, or one frame per Block level. Interior
// nodes cost 0 here — their allocations (concat results, for-bindings)
// charge at their creation point, after their own Step. T11 rows
// (Q1): one ListSlotBytes slot per list element; per dict entry the
// decoded key bytes plus DictEntryOverhead. Index/len reuse values
// and charge nothing beyond their own Step.
func memCostOf(node parser.Stmt) int64 {
	switch typed := node.(type) {
	case *parser.Block:
		return budget.FrameBytes
	case *parser.IntLit:
		return budget.IntBytes
	case *parser.BoolLit:
		return budget.BoolBytes
	case *parser.NilLit:
		return 0
	case *parser.StringLit:
		return decodedLen(typed.Value)
	case *parser.ListLit:
		return int64(len(typed.Elems)) * budget.ListSlotBytes
	case *parser.DictLit:
		var total int64
		for _, key := range typed.Keys {
			total += decodedLen(key.Value) + budget.DictEntryOverhead
		}
		return total
	default:
		return 0
	}
}

// decodedLen counts the decoded bytes of a raw string literal without
// allocating: it mirrors the evalString scan, and the shared
// stringEscapes table below is the single definition both rely on —
// the parity test fails loudly if they ever disagree.
func decodedLen(raw string) int64 {
	var size int64
	for idx := 1; idx+1 < len(raw); idx++ {
		if raw[idx] == '\\' {
			idx++
		}
		size++
	}
	return size
}

// outcomeOf maps a Run failure to its trace outcome: the S4 rule
// that stopped it, or OutcomeOK when err is nil. Every Run fault
// path returns a typed checker/budget/runtime error, so the fallback
// is unreachable — it exists so an untyped surprise still yields a
// trace instead of an empty outcome.
func outcomeOf(err error) string {
	if err == nil {
		return trace.OutcomeOK
	}
	var checkErr *checker.Error
	if errors.As(err, &checkErr) {
		return checkErr.Rule
	}
	var budgetErr *budget.Error
	if errors.As(err, &budgetErr) {
		return budgetErr.Rule
	}
	var runErr *Error
	if errors.As(err, &runErr) {
		return runErr.Rule
	}
	return "error"
}

// Run evaluates prog and returns its value, its bounded output, and
// its canonical trace artifact (S7). src MUST be the exact source
// text prog was parsed from: the trace hashes src while evaluation
// runs prog, so a mismatch would silently attribute one program's
// execution to another program's hash. Parse-once-run-once callers
// satisfy this by construction.
// It pre-flights with
// checker.Check under the same host (a nil prog yields Nil
// with no emission and no charge), derives a timeout from
// limit.Wall when positive, then walks the tree charging one
// budget step per AST node. After a clean eval it charges the total
// emission bytes once against Out (post-eval, cancel first), then
// bounds the emission with Bound for the artifact. The Trace is
// populated on every path — success carries outcome ok, failures
// carry the stopping S4 rule with the quotas consumed so far — so
// every execution, clean or fail-closed, leaves citable evidence.
// Failed runs emit no output (fail-closed: Output empty). Source
// text travels only into the trace hash, never in the clear.
// Pre-flight faults come back as *checker.Error, quota faults as
// *budget.Error, evaluation faults as *runtime.Error — all
// S4-shaped and distinguishable.
func Run(ctx context.Context, src string, prog *parser.Program, host checker.Host, limit budget.Budget) (Result, trace.Trace, error) {
	lines := lexer.NewLineTable(src)
	fail := func(res Result, tracker *budget.Tracker, err error) (Result, trace.Trace, error) {
		var steps int
		var mem int64
		var out int
		if tracker != nil {
			steps, mem, out = tracker.UsedSteps(), tracker.UsedMem(), tracker.UsedOut()
		}
		return res, trace.Emit(trace.EmitParams{Src: src, Steps: steps, Mem: mem, Out: out, Output: "", Truncated: false, Outcome: outcomeOf(err)}), err
	}
	if prog == nil {
		return Result{Value: Nil{}}, trace.Emit(trace.EmitParams{Src: src, Outcome: trace.OutcomeOK}), nil
	}
	if limit.Wall > 0 {
		var stop context.CancelFunc
		ctx, stop = context.WithTimeout(ctx, limit.Wall)
		defer stop()
	}
	if err := checker.Check(prog, host); err != nil {
		return fail(Result{}, nil, err)
	}
	state := &machine{
		ctx:     ctx,
		tracker: budget.New(limit, src),
		allow:   host.Allow,
		impls:   host.Impls,
		sigs:    host.Sigs,
		top:     &frame{vars: make(map[string]Value)},
		lines:   lines,
	}
	state.cur = state.top
	value, err := state.evalProgram(prog)
	if err != nil {
		return fail(Result{}, state.tracker, err)
	}
	// Emission order (owner-pinned): Out first (exceeds? fail with
	// out-exceeded), then Tijera. A single post-eval charge keeps the
	// cancel > mem > steps > out precedence: eval faults return
	// above, and AddOut checks the context before the quota.
	emission := &strings.Builder{}
	for _, printed := range state.prints {
		emission.WriteString(printed)
	}
	rendered, err := renderValue(value, lines, prog.Span)
	if err != nil {
		return fail(Result{}, state.tracker, err)
	}
	emission.WriteString(rendered)
	full := emission.String()
	if err := state.tracker.AddOut(state.ctx, prog.Span, len(full)); err != nil {
		return fail(Result{}, state.tracker, err)
	}
	bounded, truncated := Bound(full)
	res := Result{Value: value, Output: bounded, Truncated: truncated}
	return res, trace.Emit(trace.EmitParams{
		Src: src, Steps: state.tracker.UsedSteps(), Mem: state.tracker.UsedMem(), Out: state.tracker.UsedOut(),
		Output: bounded, Truncated: truncated, Outcome: trace.OutcomeOK,
	}), nil
}

func (state *machine) evalProgram(prog *parser.Program) (Value, error) {
	if err := state.tracker.Step(state.ctx, prog.Span); err != nil {
		return nil, err
	}
	result := Value(Nil{})
	for _, stmt := range prog.Stmts {
		next, err := state.evalNode(stmt)
		if err != nil {
			return nil, err
		}
		result = next
	}
	return result, nil
}

// evalNode charges the node's fixed memory cost first, then one
// step, then evaluates it. Mem-before-Step keeps the documented
// precedence (cancel > mem > steps): every Alloc checks the context
// first, and memory is spent before steps at every node that
// allocates. The checker pre-flight guarantees bound idents and
// allowed callees, so the undefined-name and unbound-callable guards
// below are interior: they cite Check as their producer and carry no
// direct pin.
func (state *machine) evalNode(node parser.Stmt) (Value, error) {
	if err := state.tracker.Alloc(state.ctx, node.NodeSpan(), memCostOf(node)); err != nil {
		return nil, err
	}
	if err := state.tracker.Step(state.ctx, node.NodeSpan()); err != nil {
		return nil, err
	}
	switch typed := node.(type) {
	case *parser.Block:
		return state.evalBlock(typed)
	case *parser.IfStmt:
		return state.evalIf(typed)
	case *parser.ForStmt:
		return state.evalFor(typed)
	case *parser.CallExpr:
		return state.evalCall(typed)
	case *parser.AssignStmt:
		return state.evalAssign(typed)
	case *parser.DefStmt:
		return state.evalDef(typed)
	case *parser.Ident:
		return state.evalIdent(typed)
	case *parser.IntLit:
		return state.evalInt(typed)
	case *parser.StringLit:
		return state.evalString(typed)
	case *parser.BoolLit:
		return Bool(typed.Val), nil
	case *parser.NilLit:
		return Nil{}, nil
	case *parser.BinaryExpr:
		return state.evalBinary(typed)
	case *parser.UnaryExpr:
		return state.evalUnary(typed)
	case *parser.ListLit:
		return state.evalList(typed)
	case *parser.ListComp:
		return state.evalListComp(typed)
	case *parser.DictLit:
		return state.evalDict(typed)
	case *parser.DictComp:
		return state.evalDictComp(typed)
	case *parser.IndexExpr:
		return state.evalIndex(typed)
	default:
		// Fail closed: future AST nodes must opt into evaluation.
		// Unreachable today — the switch is exhaustive over the T7
		// grammar — so a new node errors loudly here instead of
		// running silently.
		return nil, state.fail(RuleUnsupportedNode,
			fmt.Sprintf("unsupported node %T", node), node.NodeSpan())
	}
}

func (state *machine) evalBlock(block *parser.Block) (Value, error) {
	result := Value(Nil{})
	for _, stmt := range block.Stmts {
		next, err := state.evalNode(stmt)
		if err != nil {
			return nil, err
		}
		result = next
	}
	return result, nil
}

func (state *machine) evalIf(stmt *parser.IfStmt) (Value, error) {
	cond, err := state.evalNode(stmt.Cond)
	if err != nil {
		return nil, err
	}
	guard, ok := cond.(Bool)
	if !ok {
		return nil, state.fail(RuleCondNotBool,
			fmt.Sprintf("if condition must be bool, got %s (rule: %s)", typeName(cond), RuleCondNotBool),
			stmt.Cond.NodeSpan())
	}
	if bool(guard) {
		return state.evalNode(stmt.Then)
	}
	if stmt.Else == nil {
		return Nil{}, nil
	}
	return state.evalNode(stmt.Else)
}

// elemsOf materializes the iteration values of a `for`/comprehension
// iterable (T17): ints keep the legacy 0..n-1 range (F6 intacto),
// lists yield their elements left to right, dicts yield their keys in
// sorted order (maps carry no order; sorted is deterministic).
// Anything else stays rule not-iterable. The int range grows
// incrementally with one Step plus one slot-plus-int Alloc per
// element (mirroring evalRange), so hostile spans fail closed on
// quota instead of preallocating the full range. Callers propagate
// quota refusals unchanged.
func (state *machine) elemsOf(iter Value, span lexer.Span) ([]Value, error) {
	switch typed := iter.(type) {
	case Int:
		if typed <= 0 {
			return nil, nil
		}
		// Int ranges are handled lazily by evalFor/evalClauses
		// (no materialization, no extra quota beyond the
		// per-iteration binding/body charges), so this branch
		// only sees small spans in practice. Grow incrementally
		// without a typed cap to avoid a huge preallocation
		// panicking before any quota trips.
		var elems []Value
		for counter := int64(0); counter < int64(typed); counter++ {
			elems = append(elems, Int(counter))
		}
		return elems, nil
	case List:
		return []Value(typed), nil
	case Dict:
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		elems := make([]Value, 0, len(keys))
		for _, key := range keys {
			elems = append(elems, String(key))
		}
		return elems, nil
	default:
		return nil, state.fail(RuleNotIterable,
			fmt.Sprintf("for iterable must be int, list or dict, got %s (rule: %s)", typeName(iter), RuleNotIterable),
			span)
	}
}

func (state *machine) evalFor(stmt *parser.ForStmt) (Value, error) {
	iter, err := state.evalNode(stmt.Iter)
	if err != nil {
		return nil, err
	}
	name := stmt.Var.Name
	previous, hadPrevious := state.cur.vars[name]
	result := Value(Nil{})
	// Int ranges iterate lazily (0..n-1) without materializing
	// the full slice: hostile spans fail closed via the
	// per-iteration binding/body quota instead of OOMing in
	// elemsOf before any Step/Alloc trips.
	if count, ok := iter.(Int); ok {
		if count > 0 {
			for counter := int64(0); counter < int64(count); counter++ {
				if err := state.tracker.Alloc(state.ctx, stmt.Var.Span, int64(len(name))+budget.BindingOverhead); err != nil {
					return nil, err
				}
				state.cur.vars[name] = Int(counter)
				body, err := state.evalNode(stmt.Body)
				if err != nil {
					return nil, err
				}
				result = body
			}
		}
		if hadPrevious {
			state.cur.vars[name] = previous
		} else {
			delete(state.cur.vars, name)
		}
		return result, nil
	}
	elems, fail := state.elemsOf(iter, stmt.Iter.NodeSpan())
	if fail != nil {
		return nil, fail
	}
	for _, elem := range elems {
		// Every iteration writes a fresh binding: charge len(name)
		// plus the map-entry overhead. The restore below reuses the
		// entry and charges nothing.
		if err := state.tracker.Alloc(state.ctx, stmt.Var.Span, int64(len(name))+budget.BindingOverhead); err != nil {
			return nil, err
		}
		state.cur.vars[name] = elem
		body, err := state.evalNode(stmt.Body)
		if err != nil {
			return nil, err
		}
		result = body
	}
	if hadPrevious {
		state.cur.vars[name] = previous
	} else {
		delete(state.cur.vars, name)
	}
	return result, nil
}

// evalCall gates the callee through allow (nil opens all, mirroring
// Check), then dispatches: print evaluates its single arg and appends
// the render to the sink, yielding nil; len evaluates its single arg
// and yields the count (list elements, string bytes, dict keys)
// without Mem charge (index/len reuse values); range builds the
// Starlark-style list. A program-defined function wins over any
// registry entry of the same name (prevuelo checks `def` before
// Sigs). A registered host implementation runs synchronously with
// the run context and yields its value (T18, S5-exec); a known tool
// with no implementation fails closed with rule host-failure; an
// unknown name keeps the T14 open gate (args evaluate, yields nil).
// Operand types stay runtime-owned: anything but exactly 1 fitting
// argument fails closed as type-error naming the builtin. The
// pre-flight pins the same arity first (rule arity-mismatch), so the
// checks below are interior defense — the gate duplicates the
// pre-flight by design: eval never trusts the caller to have checked.
func (state *machine) evalCall(call *parser.CallExpr) (Value, error) {
	name := call.Func.Name
	if state.allow != nil && !state.allow(name) {
		return nil, state.fail(RuleUnboundCallable,
			fmt.Sprintf("unbound callable %q (rule: %s)", name, RuleUnboundCallable),
			call.Func.Span)
	}
	if name == printBuiltin {
		if len(call.Args) != 1 {
			return nil, state.fail(RuleTypeError,
				fmt.Sprintf("print needs exactly 1 argument, got %d (rule: %s)", len(call.Args), RuleTypeError),
				call.Span)
		}
		rendered, err := state.evalNode(call.Args[0])
		if err != nil {
			return nil, err
		}
		text, err := renderValue(rendered, state.lines, call.Span)
		if err != nil {
			return nil, err
		}
		state.prints = append(state.prints, text)
		return Nil{}, nil
	}
	if name == lenBuiltin {
		if len(call.Args) != 1 {
			return nil, state.fail(RuleTypeError,
				fmt.Sprintf("len needs exactly 1 argument, got %d (rule: %s)", len(call.Args), RuleTypeError),
				call.Span)
		}
		operand, err := state.evalNode(call.Args[0])
		if err != nil {
			return nil, err
		}
		switch sized := operand.(type) {
		case List:
			return Int(len(sized)), nil
		case String:
			return Int(len(string(sized))), nil
		case Dict:
			return Int(len(sized)), nil
		default:
			return nil, state.fail(RuleTypeError,
				fmt.Sprintf("len needs a list, string or dict, got %s (rule: %s)", typeName(operand), RuleTypeError),
				call.Span)
		}
	}
	if name == rangeBuiltin {
		return state.evalRange(call)
	}
	// T17: program-defined functions resolve through the scope
	// chain (closure first, never the registry). A known non-function
	// value in call position is an interior type-error — prevuelo
	// refuses it first with the same rule, and eval never trusts the
	// caller to have checked.
	if value, ok := state.lookup(name); ok {
		if fn, ok := value.(Func); ok {
			return state.evalFuncCall(call, fn)
		}
		return nil, state.fail(RuleTypeError,
			fmt.Sprintf("%q is not callable, got %s (rule: %s)", name, typeName(value), RuleTypeError),
			call.Func.Span)
	}
	// T18: S5-exec dispatch. A registered implementation runs
	// synchronously with the run context and yields its value. A
	// known tool (with a Sig) but no implementation fails closed
	// here with rule host-failure, never a silent nil. An unknown
	// name keeps the T14 open gate: its args evaluate for their
	// steps and the call yields nil.
	if impl, ok := state.impls[name]; ok {
		return state.dispatchCall(call, name, impl)
	}
	return state.evalOpenCall(call, name)
}

// evalOpenCall runs the T14 open gate for names with no registered
// implementation: a known tool (with a Sig) fails closed with rule
// host-failure, never a silent nil; an unknown name evaluates its
// args for their steps and yields nil.
func (state *machine) evalOpenCall(call *parser.CallExpr, name string) (Value, error) {
	if _, known := state.sigs[name]; known {
		return nil, state.fail(RuleHostFailure,
			fmt.Sprintf("host tool %q has no implementation (rule: %s)", name, RuleHostFailure),
			call.Func.Span)
	}
	for _, arg := range call.Args {
		if _, err := state.evalNode(arg); err != nil {
			return nil, err
		}
	}
	for _, kw := range call.Kwargs {
		if _, err := state.evalNode(kw.Value); err != nil {
			return nil, err
		}
	}
	return Nil{}, nil
}

// dispatchCall runs one registered host-tool implementation (T18,
// S5-exec): positional args evaluate left to right, kwargs in source
// order (a duplicate name is an interior type-error — prevuelo
// refuses it first through matchHostCall, and eval never trusts the
// caller to have checked), then one dispatch step charges before the
// call (quota-first and cancel-first: an exhausted quota or a done
// context fails closed before the implementation runs), the provider
// runs synchronously with the run context, and its return charges
// Alloc by measured size with saturation. Any provider error maps to
// the same host-failure rule Check uses, naming the tool plus the
// cause — inputs never enter the message, so secrets stay out of the
// clear. A Func return (top-level or nested) refuses: the seam is
// data-only. A Go-nil return coerces to Nil.
func (state *machine) dispatchCall(call *parser.CallExpr, name string, impl checker.Provider) (Value, error) {
	positionals := make([]checker.Value, 0, len(call.Args))
	for _, arg := range call.Args {
		value, err := state.evalNode(arg)
		if err != nil {
			return nil, err
		}
		positionals = append(positionals, value)
	}
	keyworded := make(map[string]checker.Value, len(call.Kwargs))
	for _, kw := range call.Kwargs {
		if _, dup := keyworded[kw.Name.Name]; dup {
			return nil, state.fail(RuleTypeError,
				fmt.Sprintf("%q got duplicate argument %q (rule: %s)", name, kw.Name.Name, RuleTypeError),
				kw.Name.Span)
		}
		value, err := state.evalNode(kw.Value)
		if err != nil {
			return nil, err
		}
		keyworded[kw.Name.Name] = value
	}
	if err := state.tracker.Step(state.ctx, call.Span); err != nil {
		return nil, err
	}
	returned, err := impl(state.ctx, positionals, keyworded)
	if err != nil {
		return nil, state.fail(RuleHostFailure,
			fmt.Sprintf("host tool %q failed: %v (rule: %s)", name, err, RuleHostFailure),
			call.Span)
	}
	if returned == nil {
		return Nil{}, nil
	}
	sized, ok := returned.(Value)
	if !ok {
		return nil, state.fail(RuleHostFailure,
			fmt.Sprintf("host tool %q returned a non-data value (rule: %s)", name, RuleHostFailure),
			call.Span)
	}
	if _, isFunc := sized.(Func); isFunc {
		return nil, state.fail(RuleHostFailure,
			fmt.Sprintf("host tool %q returned a function, want data (rule: %s)", name, RuleHostFailure),
			call.Span)
	}
	size, ok := valueBytes(sized)
	if !ok {
		return nil, state.fail(RuleHostFailure,
			fmt.Sprintf("host tool %q returned a non-data value (rule: %s)", name, RuleHostFailure),
			call.Span)
	}
	if err := state.tracker.Alloc(state.ctx, call.Span, size); err != nil {
		return nil, err
	}
	return sized, nil
}

// addSat adds with saturation at math.MaxInt64: measurement never
// wraps past int64 range, so hostile shapes fail closed on quota
// instead of underflowing into a free pass (mirroring repeatString).
func addSat(first, second int64) int64 {
	if second > 0 && first > math.MaxInt64-second {
		return math.MaxInt64
	}
	return first + second
}

// valueBytes measures the Mem quota a dispatched return costs (T18,
// S5): the same unit table eval charges (IntBytes, BoolBytes,
// ListSlotBytes, DictEntryOverhead, decoded string bytes). Anything
// but the data values (Func, foreign seam values) reports false —
// the caller refuses them with host-failure, never charges them.
func valueBytes(value Value) (int64, bool) {
	switch typed := value.(type) {
	case Nil:
		return 0, true
	case Bool:
		return budget.BoolBytes, true
	case Int:
		return budget.IntBytes, true
	case String:
		return int64(len(string(typed))), true
	case List:
		total := int64(len(typed)) * budget.ListSlotBytes
		for _, elem := range typed {
			size, ok := valueBytes(elem)
			if !ok {
				return 0, false
			}
			total = addSat(total, size)
		}
		return total, true
	case Dict:
		var total int64
		for key, elem := range typed {
			size, ok := valueBytes(elem)
			if !ok {
				return 0, false
			}
			total = addSat(addSat(total, int64(len(key))), addSat(budget.DictEntryOverhead, size))
		}
		return total, true
	default:
		return 0, false
	}
}

// maxHostPayloadBytes bounds provider-side JSON payloads before parsing:
// the bridge refuses anything larger with rule type-error, so a
// hostile payload cannot turn parsing itself into a DoS vector.
const maxHostPayloadBytes = 1 << 20

// ValueFromJSON converts a host-side JSON payload into a data Value
// (bridge coercion, exact-or-refuse): null/bool/string pass through,
// numbers convert only when exactly integral and in int64 range
// (decoded with json.Number and parsed digit-by-digit, never through
// float64, never through big integers — hostile magnitudes like
// "1e999999999" refuse in O(length)), arrays and objects convert
// recursively; fractional, out-of-range, malformed and oversize
// payloads refuse with rule type-error. The bridge never invents
// precision and never smuggles handles. Float literals stay rejected
// in the language; only host JSON crosses here.
func ValueFromJSON(data []byte) (Value, error) {
	if len(data) > maxHostPayloadBytes {
		return nil, &Error{Rule: RuleTypeError, Msg: fmt.Sprintf("host payload exceeds %d bytes (rule: %s)", maxHostPayloadBytes, RuleTypeError)}
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var native any
	if err := dec.Decode(&native); err != nil {
		return nil, &Error{Rule: RuleTypeError, Msg: fmt.Sprintf("host payload is not JSON (rule: %s)", RuleTypeError)}
	}
	// A second Decode distinguishes clean EOF from any trailing bytes:
	// only io.EOF (trailing whitespace) accepts. dec.More reports
	// false when the trailer starts with ] or }, so it cannot gate here.
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, &Error{Rule: RuleTypeError, Msg: fmt.Sprintf("host payload has trailing data (rule: %s)", RuleTypeError)}
	}
	return valueFromNative(native)
}

// valueFromNative converts decoder output; total over JSON shapes —
// every shape the decoder can produce is covered, anything else is
// a host bug refused fail-closed.
func valueFromNative(native any) (Value, error) {
	switch typed := native.(type) {
	case nil:
		return Nil{}, nil
	case bool:
		return Bool(typed), nil
	case string:
		return String(typed), nil
	case json.Number:
		return exactIntFromNumber(typed)
	case []any:
		list := make(List, 0, len(typed))
		for _, elem := range typed {
			converted, err := valueFromNative(elem)
			if err != nil {
				return nil, err
			}
			list = append(list, converted)
		}
		return list, nil
	case map[string]any:
		dict := make(Dict, len(typed))
		for key, elem := range typed {
			converted, err := valueFromNative(elem)
			if err != nil {
				return nil, err
			}
			dict[key] = converted
		}
		return dict, nil
	default:
		return nil, &Error{Rule: RuleTypeError, Msg: fmt.Sprintf("unsupported host JSON value %T (rule: %s)", native, RuleTypeError)}
	}
}

// exactIntFromNumber converts an integral in-range JSON number to Int:
// NaN/Inf (not producible by the decoder, refused anyway), fractions
// and out-of-range magnitudes refuse with rule type-error — never a
// silent rounding, never an overflowing conversion. The parse is
// digit-by-digit over the literal, so hostile magnitudes refuse in
// O(length) with no big-integer allocation.
func exactIntFromNumber(n json.Number) (Int, error) {
	refuse := func() (Int, error) {
		return 0, &Error{Rule: RuleTypeError, Msg: fmt.Sprintf("host number %s is not an exact int64 (rule: %s)", string(n), RuleTypeError)}
	}
	neg, digits, ok := intDigits(string(n))
	if !ok || len(digits) > 19 {
		return refuse()
	}
	if digits == "" {
		return 0, nil
	}
	// Parse with the sign attached so the int64 minimum
	// (-9223372036854775808, magnitude one past MaxInt64) converts
	// instead of overflowing a positive ParseInt before negation.
	signed := digits
	if neg {
		signed = "-" + digits
	}
	num, err := strconv.ParseInt(signed, 10, 64)
	if err != nil {
		return refuse()
	}
	return Int(num), nil
}

// intDigits parses a JSON number literal into sign plus integer digit
// string: fractions must be all-zero (else the value is not exact),
// the value is scaled by the exponent, and magnitudes over 19 digits
// refuse upstream (int64 tops out at 19 digits). Pure O(length)
// digit work — no float64, no big integers, so hostile magnitudes
// refuse cheaply instead of allocating.
func intDigits(s string) (neg bool, digits string, ok bool) {
	mant, expStr, neg, ok := splitJSONNumber(s)
	if !ok {
		return false, "", false
	}
	exp, ok := boundedExp(expStr)
	if !ok {
		return false, "", false
	}
	intPart, fracPart, ok := splitFrac(mant)
	if !ok {
		return false, "", false
	}
	if !allDigits(intPart + fracPart) {
		return false, "", false
	}
	digits, ok = scaleDigits(intPart, fracPart, exp)
	if !ok {
		return false, "", false
	}
	return neg, digits, true
}

// splitJSONNumber separates sign, mantissa and exponent of a JSON
// number literal; empty mantissas refuse.
func splitJSONNumber(s string) (mant, expStr string, neg bool, ok bool) {
	if strings.HasPrefix(s, "-") {
		neg = true
		s = s[1:]
	} else {
		s = strings.TrimPrefix(s, "+")
	}
	mant, expStr = s, "0"
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		mant, expStr = s[:i], s[i+1:]
	}
	if mant == "" {
		return "", "", false, false
	}
	return mant, expStr, neg, true
}

// boundedExp parses the exponent and caps its magnitude: anything
// past ±25 cannot land in int64, so it refuses before any scaling
// work turns a hostile magnitude into an allocation.
func boundedExp(expStr string) (int, bool) {
	exp, err := strconv.Atoi(expStr)
	if err != nil || exp > 25 || exp < -25 {
		return 0, false
	}
	return exp, true
}

// splitFrac separates integer and fraction parts; a literal with
// neither refuses.
func splitFrac(mant string) (intPart, fracPart string, ok bool) {
	intPart, fracPart = mant, ""
	if i := strings.Index(mant, "."); i >= 0 {
		intPart, fracPart = mant[:i], mant[i+1:]
	}
	if intPart == "" && fracPart == "" {
		return "", "", false
	}
	return intPart, fracPart, true
}

// allDigits reports whether every character is an ASCII digit.
func allDigits(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// scaleDigits strips leading zeros, cancels a negative exponent
// against trailing zeros (2.0 → 2, never 2.5 → 2), and appends
// zeros for a positive exponent. A surviving negative exponent
// means a fraction: refuse.
func scaleDigits(intPart, fracPart string, exp int) (string, bool) {
	digits := strings.TrimLeft(intPart+fracPart, "0")
	if digits == "" {
		return "", true
	}
	exp -= len(fracPart)
	for len(digits) > 0 && exp < 0 && strings.HasSuffix(digits, "0") {
		digits = digits[:len(digits)-1]
		exp++
	}
	if exp < 0 {
		return "", false
	}
	digits += strings.Repeat("0", exp)
	return digits, true
}

// evalRange builds the Starlark-style integer list (T17, S2):
// range(stop), range(start, stop), range(start, stop, step). The
// list grows incrementally with one Step and one slot-plus-int Alloc
// per element, so hostile spans fail closed on quota instead of
// materializing — never a precomputed giant. Zero step is a
// positioned type-error; empty spans yield [].
func (state *machine) evalRange(call *parser.CallExpr) (Value, error) {
	if len(call.Args) < 1 || len(call.Args) > 3 {
		return nil, state.fail(RuleTypeError,
			fmt.Sprintf("range needs 1-3 arguments, got %d (rule: %s)", len(call.Args), RuleTypeError),
			call.Span)
	}
	bounds := make([]int64, len(call.Args))
	for idx, arg := range call.Args {
		value, err := state.evalNode(arg)
		if err != nil {
			return nil, err
		}
		number, ok := value.(Int)
		if !ok {
			return nil, state.fail(RuleTypeError,
				fmt.Sprintf("range args must be int, got %s (rule: %s)", typeName(value), RuleTypeError),
				arg.NodeSpan())
		}
		bounds[idx] = int64(number)
	}
	start, stop, step := int64(0), bounds[0], int64(1)
	if len(bounds) >= 2 {
		start, stop = bounds[0], bounds[1]
	}
	if len(bounds) == 3 {
		step = bounds[2]
	}
	if step == 0 {
		return nil, state.fail(RuleTypeError,
			fmt.Sprintf("range step cannot be zero (rule: %s)", RuleTypeError),
			call.Span)
	}
	out := List{}
	for value := start; (step > 0 && value < stop) || (step < 0 && value > stop); value += step {
		// One step per element keeps the quota exact on long
		// spans; one slot-plus-int keeps Mem exact. Overflow of
		// value wraps, but the step quota trips first — every
		// iteration spends one.
		if err := state.tracker.Step(state.ctx, call.Span); err != nil {
			return nil, err
		}
		if err := state.tracker.Alloc(state.ctx, call.Span, budget.ListSlotBytes+budget.IntBytes); err != nil {
			return nil, err
		}
		out = append(out, Int(value))
	}
	return out, nil
}

func (state *machine) evalIdent(ident *parser.Ident) (Value, error) {
	value, ok := state.lookup(ident.Name)
	if !ok {
		return nil, state.fail(RuleUndefinedName,
			fmt.Sprintf("undefined name %q (rule: %s)", ident.Name, RuleUndefinedName),
			ident.Span)
	}
	return value, nil
}

// evalAssign runs `name = value` (T17, S2): the value evaluates in
// the current scope, then binds there — at top level that is a
// global. Every write charges its binding (name bytes plus the
// map-entry overhead, mirroring the for-binding); the statement value
// is the assigned value, so `result = {...}` yields the dict.
func (state *machine) evalAssign(stmt *parser.AssignStmt) (Value, error) {
	value, err := state.evalNode(stmt.Value)
	if err != nil {
		return nil, err
	}
	if err := state.tracker.Alloc(state.ctx, stmt.Target.Span, int64(len(stmt.Target.Name))+budget.BindingOverhead); err != nil {
		return nil, err
	}
	state.cur.vars[stmt.Target.Name] = value
	return value, nil
}

// evalDef runs `def name(params) { body }` (T17, S2): defaults
// evaluate once in the defining scope, the function captures it as
// closure, and the name binds there — before any call, so recursion
// resolves. Redefinition overwrites. The statement value is nil.
func (state *machine) evalDef(stmt *parser.DefStmt) (Value, error) {
	params := make([]FuncParam, 0, len(stmt.Params))
	for _, param := range stmt.Params {
		bound := FuncParam{Name: param.Name.Name}
		if param.Default != nil {
			value, err := state.evalNode(param.Default)
			if err != nil {
				return nil, err
			}
			bound.Default, bound.HasDefault = value, true
		}
		params = append(params, bound)
	}
	if err := state.tracker.Alloc(state.ctx, stmt.Name.Span, int64(len(stmt.Name.Name))+budget.BindingOverhead); err != nil {
		return nil, err
	}
	state.funcSeq++
	state.cur.vars[stmt.Name.Name] = Func{Params: params, Body: stmt.Body, Closure: state.cur, ID: state.funcSeq}
	return Nil{}, nil
}

// evalFuncCall invokes a user function (T17, S2): positionals fill
// parameters left to right, keywords match by name in any order,
// defaults fill the rest. The call runs in a child of the defining
// closure, so recursion and nesting resolve; the body value (last
// statement, nil when empty) is the return. Count faults (too many
// positionals, missing required) are interior arity-mismatch —
// prevuelo pins the same shapes first with the same rule, and eval
// never trusts the caller to have checked. Name faults (unknown or
// duplicate keywords) stay type-error, mirroring prevuelo exactly.
func (state *machine) evalFuncCall(call *parser.CallExpr, fn Func) (Value, error) {
	if len(call.Args) > len(fn.Params) {
		return nil, state.fail(RuleArityMismatch,
			fmt.Sprintf("%q takes %s, got %d arguments (rule: %s)", call.Func.Name, funcExpectation(fn), len(call.Args)+len(call.Kwargs), RuleArityMismatch),
			call.Span)
	}
	matched := make([]Value, len(fn.Params))
	filled := make([]bool, len(fn.Params))
	for idx, arg := range call.Args {
		value, err := state.evalNode(arg)
		if err != nil {
			return nil, err
		}
		matched[idx], filled[idx] = value, true
	}
	for _, kw := range call.Kwargs {
		idx := -1
		for paramIdx, param := range fn.Params {
			if param.Name == kw.Name.Name {
				idx = paramIdx
				break
			}
		}
		if idx < 0 {
			return nil, state.fail(RuleTypeError,
				fmt.Sprintf("%q got an unknown keyword argument %q (rule: %s)", call.Func.Name, kw.Name.Name, RuleTypeError),
				kw.Name.Span)
		}
		if filled[idx] {
			return nil, state.fail(RuleTypeError,
				fmt.Sprintf("%q got duplicate argument %q (rule: %s)", call.Func.Name, kw.Name.Name, RuleTypeError),
				kw.Name.Span)
		}
		value, err := state.evalNode(kw.Value)
		if err != nil {
			return nil, err
		}
		matched[idx], filled[idx] = value, true
	}
	for idx, param := range fn.Params {
		if filled[idx] {
			continue
		}
		if !param.HasDefault {
			return nil, state.fail(RuleArityMismatch,
				fmt.Sprintf("%q takes %s, got %d arguments (rule: %s)", call.Func.Name, funcExpectation(fn), len(call.Args)+len(call.Kwargs), RuleArityMismatch),
				call.Span)
		}
		matched[idx] = param.Default
	}
	saved := state.cur
	state.cur = &frame{parent: fn.Closure, vars: make(map[string]Value)}
	defer func() { state.cur = saved }()
	for idx, param := range fn.Params {
		if err := state.tracker.Alloc(state.ctx, call.Span, int64(len(param.Name))+budget.BindingOverhead); err != nil {
			return nil, err
		}
		state.cur.vars[param.Name] = matched[idx]
	}
	return state.evalNode(fn.Body)
}

// funcExpectation renders the accepted range of a bound function:
// one number for exact counts, min-max for defaulted tails.
func funcExpectation(fn Func) string {
	required := 0
	for _, param := range fn.Params {
		if !param.HasDefault {
			required++
			continue
		}
		break
	}
	if required == len(fn.Params) {
		if len(fn.Params) == 1 {
			return "1 argument"
		}
		return fmt.Sprintf("%d arguments", len(fn.Params))
	}
	return fmt.Sprintf("%d-%d arguments", required, len(fn.Params))
}

func (state *machine) evalInt(lit *parser.IntLit) (Value, error) {
	number, err := strconv.ParseInt(lit.Value, 10, 64)
	if err != nil {
		return nil, state.fail(RuleIntOutOfRange,
			fmt.Sprintf("integer %q out of range (rule: %s)", lit.Value, RuleIntOutOfRange),
			lit.Span)
	}
	return Int(number), nil
}

// stringEscapes is the single pinned escape table both string styles
// share (lexer.scanString admits exactly these; decodedLen mirrors the
// scan). Both quote escapes work in both styles, Starlark-like, so
// 'it\'s' and "say \"hi\"" evaluate without a style-dependent arm.
var stringEscapes = map[byte]byte{
	'\\': '\\',
	'"':  '"',
	'\'': '\'',
	'n':  '\n',
	't':  '\t',
	'r':  '\r',
}

func (state *machine) evalString(lit *parser.StringLit) (Value, error) {
	raw := lit.Value
	// Pre-charged by memCostOf: cap the buffer at the exact decoded
	// length so the appends below never grow past the quota spent.
	decoded := make([]byte, 0, decodedLen(raw))
	for idx := 1; idx+1 < len(raw); idx++ {
		char := raw[idx]
		if char != '\\' {
			decoded = append(decoded, char)
			continue
		}
		idx++
		decodedByte, ok := stringEscapes[raw[idx]]
		if !ok {
			// Defensive: the lexer rejects every other escape, so
			// this arm cites the lexer as its producer and carries
			// no direct pin.
			return nil, state.fail(RuleTypeError,
				fmt.Sprintf("invalid string escape (rule: %s)", RuleTypeError),
				lit.Span)
		}
		decoded = append(decoded, decodedByte)
	}
	return String(decoded), nil
}

// evalList builds a list literal left to right (T11, S2): the
// container bytes were pre-charged by memCostOf (one slot per
// element), each element charges its own literal through evalNode.
// The result aliases nothing — a fresh immutable tree.
func (state *machine) evalList(lit *parser.ListLit) (Value, error) {
	elems := make(List, 0, len(lit.Elems))
	for _, elem := range lit.Elems {
		value, err := state.evalNode(elem)
		if err != nil {
			return nil, err
		}
		elems = append(elems, value)
	}
	return elems, nil
}

// evalDict builds a dict literal in source order (T11, S2): keys
// decode inline with no extra charge (their bytes plus overhead were
// pre-charged by memCostOf), values evaluate left to right through
// evalNode. A duplicate key keeps the last value.
func (state *machine) evalDict(lit *parser.DictLit) (Value, error) {
	dict := make(Dict, len(lit.Keys))
	for idx, key := range lit.Keys {
		decoded, err := state.evalString(key)
		if err != nil {
			return nil, err
		}
		name, ok := decoded.(String)
		if !ok {
			return nil, state.fail(RuleTypeError,
				fmt.Sprintf("dict key must decode to string (rule: %s)", RuleTypeError),
				key.Span)
		}
		value, err := state.evalNode(lit.Values[idx])
		if err != nil {
			return nil, err
		}
		dict[string(name)] = value
	}
	return dict, nil
}

// evalIndex applies `base[index]` (T11, S2): lists and strings index
// by int (byte offset for strings — negative or past-the-end is a
// positioned type-error, no Python semantics), dicts by string
// (non-string key or absent key is a positioned type-error), and any
// other base is a positioned type-error naming the base type.
// Results reuse the stored value: no Mem charge beyond the nodes'
// own Steps.
// indexFail builds every index refusal with one contract: the S4
// rule, the positioned span, and a message naming the refusal.
// Callers pass the message without the rule trailer — it is
// appended here, so wording and span source stay in one place.
func (state *machine) indexFail(format string, span lexer.Span, args ...any) *Error {
	return state.fail(RuleTypeError, fmt.Sprintf(format+" (rule: %s)", append(args, RuleTypeError)...), span)
}

// evalListComp builds `[elem for ... if ...]` (T17, S2): clauses
// expand left to right in a discarded child frame, so comp bindings
// never leak; each passing tuple evaluates Elem once, in order.
// Slots charge per produced element (ListSlotBytes); element values
// charge through their own evalNode.
func (state *machine) evalListComp(comp *parser.ListComp) (Value, error) {
	out := List{}
	err := state.evalClauses(comp.Clauses, 0, func() error {
		if err := state.tracker.Step(state.ctx, comp.Elem.NodeSpan()); err != nil {
			return err
		}
		elem, err := state.evalNode(comp.Elem)
		if err != nil {
			return err
		}
		if err := state.tracker.Alloc(state.ctx, comp.Elem.NodeSpan(), budget.ListSlotBytes); err != nil {
			return err
		}
		out = append(out, elem)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// evalDictComp builds `{key: value for ... if ...}` (T17, S2): keys
// must evaluate to strings (dicts are str-keyed); duplicates keep
// the last value in source order. Entries charge their key bytes
// plus the map-entry overhead each, mirroring dict literals.
func (state *machine) evalDictComp(comp *parser.DictComp) (Value, error) {
	out := Dict{}
	err := state.evalClauses(comp.Clauses, 0, func() error {
		if err := state.tracker.Step(state.ctx, comp.Key.NodeSpan()); err != nil {
			return err
		}
		keyValue, err := state.evalNode(comp.Key)
		if err != nil {
			return err
		}
		name, ok := keyValue.(String)
		if !ok {
			return state.fail(RuleTypeError,
				fmt.Sprintf("dict key must be string, got %s (rule: %s)", typeName(keyValue), RuleTypeError),
				comp.Key.NodeSpan())
		}
		value, err := state.evalNode(comp.Value)
		if err != nil {
			return err
		}
		if err := state.tracker.Alloc(state.ctx, comp.Key.NodeSpan(), int64(len(string(name)))+budget.DictEntryOverhead); err != nil {
			return err
		}
		out[string(name)] = value
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// evalClauses expands the cartesian product of comprehension clauses
// (T17): clause idx binds each value of its iterable — skipping
// tuples whose `if` filter is false — then recurses into later
// clauses; past the last clause, yield produces one element. Each
// level pushes a child frame over the defining scope and discards it
// after, so comp bindings never leak. A non-bool filter refuses with
// rule condition-not-bool, mirroring `if`.
func (state *machine) evalClauses(clauses []*parser.CompClause, idx int, yield func() error) error {
	if idx == len(clauses) {
		return yield()
	}
	clause := clauses[idx]
	iter, err := state.evalNode(clause.Iter)
	if err != nil {
		return err
	}
	// Int ranges expand lazily without materializing: hostile
	// spans fail closed via per-iteration binding/yield quota
	// instead of OOMing in elemsOf before any Step/Alloc trips.
	if count, ok := iter.(Int); ok {
		saved := state.cur
		state.cur = &frame{parent: saved, vars: make(map[string]Value)}
		defer func() { state.cur = saved }()
		name := clause.Var.Name
		if count > 0 {
			for counter := int64(0); counter < int64(count); counter++ {
				if err := state.tracker.Alloc(state.ctx, clause.Var.Span, int64(len(name))+budget.BindingOverhead); err != nil {
					return err
				}
				state.cur.vars[name] = Int(counter)
				if clause.If != nil {
					cond, err := state.evalNode(clause.If)
					if err != nil {
						return err
					}
					guard, ok := cond.(Bool)
					if !ok {
						return state.fail(RuleCondNotBool,
							fmt.Sprintf("comprehension condition must be bool, got %s (rule: %s)", typeName(cond), RuleCondNotBool),
							clause.If.NodeSpan())
					}
					if !bool(guard) {
						continue
					}
				}
				if err := state.evalClauses(clauses, idx+1, yield); err != nil {
					return err
				}
			}
		}
		return nil
	}
	elems, fail := state.elemsOf(iter, clause.Iter.NodeSpan())
	if fail != nil {
		return fail
	}
	saved := state.cur
	state.cur = &frame{parent: saved, vars: make(map[string]Value)}
	defer func() { state.cur = saved }()
	name := clause.Var.Name
	for _, elem := range elems {
		if err := state.tracker.Alloc(state.ctx, clause.Var.Span, int64(len(name))+budget.BindingOverhead); err != nil {
			return err
		}
		state.cur.vars[name] = elem
		if clause.If != nil {
			cond, err := state.evalNode(clause.If)
			if err != nil {
				return err
			}
			guard, ok := cond.(Bool)
			if !ok {
				return state.fail(RuleCondNotBool,
					fmt.Sprintf("comprehension condition must be bool, got %s (rule: %s)", typeName(cond), RuleCondNotBool),
					clause.If.NodeSpan())
			}
			if !bool(guard) {
				continue
			}
		}
		if err := state.evalClauses(clauses, idx+1, yield); err != nil {
			return err
		}
	}
	return nil
}

func (state *machine) evalIndex(expr *parser.IndexExpr) (Value, error) {
	base, err := state.evalNode(expr.Base)
	if err != nil {
		return nil, err
	}
	index, err := state.evalNode(expr.Index)
	if err != nil {
		return nil, err
	}
	switch typed := base.(type) {
	case List:
		position, ok := index.(Int)
		if !ok {
			return nil, state.indexFail("list index must be int, got %s", expr.Index.NodeSpan(), typeName(index))
		}
		if position < 0 {
			return nil, state.indexFail("negative list index %d", expr.Index.NodeSpan(), int64(position))
		}
		if int64(position) >= int64(len(typed)) {
			return nil, state.indexFail("list index %d out of range (len %d)", expr.Index.NodeSpan(), int64(position), len(typed))
		}
		return typed[position], nil
	case String:
		position, ok := index.(Int)
		if !ok {
			return nil, state.indexFail("string index must be int, got %s", expr.Index.NodeSpan(), typeName(index))
		}
		raw := string(typed)
		if position < 0 {
			return nil, state.indexFail("negative string index %d", expr.Index.NodeSpan(), int64(position))
		}
		if int64(position) >= int64(len(raw)) {
			return nil, state.indexFail("string index %d out of range (len %d)", expr.Index.NodeSpan(), int64(position), len(raw))
		}
		return String(raw[position : position+1]), nil
	case Dict:
		key, ok := index.(String)
		if !ok {
			return nil, state.indexFail("dict index must be string, got %s", expr.Index.NodeSpan(), typeName(index))
		}
		value, ok := typed[string(key)]
		if !ok {
			return nil, state.indexFail("missing dict key %q", expr.Index.NodeSpan(), string(key))
		}
		return value, nil
	default:
		return nil, state.indexFail("not indexable: %s", expr.Base.NodeSpan(), typeName(base))
	}
}

func (state *machine) evalBinary(expr *parser.BinaryExpr) (Value, error) {
	left, err := state.evalNode(expr.Left)
	if err != nil {
		return nil, err
	}
	switch expr.Op {
	case lexer.And, lexer.Or:
		return state.evalLogic(expr, left)
	case lexer.Eq, lexer.NotEq:
		right, err := state.evalNode(expr.Right)
		if err != nil {
			return nil, err
		}
		equal := valuesEqual(left, right)
		if expr.Op == lexer.NotEq {
			equal = !equal
		}
		return Bool(equal), nil
	default:
		return state.evalArithmetic(expr, left)
	}
}

// evalLogic applies && / || with Go short-circuit: the right side
// evaluates (and costs steps) only when the left side does not decide.
func (state *machine) evalLogic(expr *parser.BinaryExpr, left Value) (Value, error) {
	guard, ok := left.(Bool)
	if !ok {
		return nil, state.fail(RuleTypeError,
			fmt.Sprintf("operator %s needs bool operands, got %s (rule: %s)",
				expr.Op, typeName(left), RuleTypeError),
			expr.Span)
	}
	if expr.Op == lexer.And && !bool(guard) {
		return Bool(false), nil
	}
	if expr.Op == lexer.Or && bool(guard) {
		return Bool(true), nil
	}
	right, err := state.evalNode(expr.Right)
	if err != nil {
		return nil, err
	}
	decider, ok := right.(Bool)
	if !ok {
		return nil, state.fail(RuleTypeError,
			fmt.Sprintf("operator %s needs bool operands, got %s (rule: %s)",
				expr.Op, typeName(right), RuleTypeError),
			expr.Span)
	}
	return Bool(bool(decider)), nil
}

// evalArithmetic applies + - * / % and the four order comparisons.
// Plus also concatenates strings; every other combination needs ints.
func (state *machine) evalArithmetic(expr *parser.BinaryExpr, left Value) (Value, error) {
	right, err := state.evalNode(expr.Right)
	if err != nil {
		return nil, err
	}
	if expr.Op == lexer.Plus {
		if first, ok := left.(String); ok {
			if second, ok := right.(String); ok {
				// A concat materializes a fresh string: charge the
				// full new length. Operands were charged when their
				// literals were entered.
				if err := state.tracker.Alloc(state.ctx, expr.Span, int64(len(first)+len(second))); err != nil {
					return nil, err
				}
				return first + second, nil
			}
		}
	}
	// T17: Starlark-style repetition covers the flood shape
	// (`'y' * 1000`). Either side may be the string; a non-positive
	// count yields the empty string (never a fault); the materialized
	// bytes charge exactly like a concat, saturating the need past
	// int64 range so hostile counts fail closed on quota, not on
	// wrap-around.
	if expr.Op == lexer.Star {
		if first, ok := left.(String); ok {
			if second, ok := right.(Int); ok {
				return state.repeatString(expr.Span, string(first), int64(second))
			}
		}
		if first, ok := left.(Int); ok {
			if second, ok := right.(String); ok {
				return state.repeatString(expr.Span, string(second), int64(first))
			}
		}
	}
	first, ok := left.(Int)
	if !ok {
		return nil, state.fail(RuleTypeError,
			fmt.Sprintf("operator %s needs int operands, got %s (rule: %s)",
				expr.Op, typeName(left), RuleTypeError),
			expr.Span)
	}
	second, ok := right.(Int)
	if !ok {
		return nil, state.fail(RuleTypeError,
			fmt.Sprintf("operator %s needs int operands, got %s (rule: %s)",
				expr.Op, typeName(right), RuleTypeError),
			expr.Span)
	}
	return state.applyIntOp(expr, int64(first), int64(second))
}

// applyIntOp is the pure integer kernel: arithmetic with fail-closed
// division, plus order comparisons. It runs on the machine only for
// positioned refusals (division by zero, unknown operator).
func (state *machine) applyIntOp(expr *parser.BinaryExpr, first, second int64) (Value, error) {
	switch expr.Op {
	case lexer.Plus:
		return Int(first + second), nil
	case lexer.Minus:
		return Int(first - second), nil
	case lexer.Star:
		return Int(first * second), nil
	case lexer.Slash, lexer.Percent:
		if second == 0 {
			return nil, state.fail(RuleDivByZero,
				fmt.Sprintf("operator %s divides by zero (rule: %s)", expr.Op, RuleDivByZero),
				expr.Span)
		}
		if expr.Op == lexer.Slash {
			return Int(first / second), nil
		}
		return Int(first % second), nil
	case lexer.Lt:
		return Bool(first < second), nil
	case lexer.Le:
		return Bool(first <= second), nil
	case lexer.Gt:
		return Bool(first > second), nil
	case lexer.Ge:
		return Bool(first >= second), nil
	default:
		return nil, state.fail(RuleUnsupportedNode,
			fmt.Sprintf("unsupported operator %s (rule: %s)", expr.Op, RuleUnsupportedNode),
			expr.Span)
	}
}

func (state *machine) evalUnary(expr *parser.UnaryExpr) (Value, error) {
	operand, err := state.evalNode(expr.Operand)
	if err != nil {
		return nil, err
	}
	switch expr.Op {
	case lexer.Not:
		guard, ok := operand.(Bool)
		if !ok {
			return nil, state.fail(RuleTypeError,
				fmt.Sprintf("operator ! needs a bool operand, got %s (rule: %s)",
					typeName(operand), RuleTypeError),
				expr.Span)
		}
		return Bool(!bool(guard)), nil
	case lexer.Minus:
		number, ok := operand.(Int)
		if !ok {
			return nil, state.fail(RuleTypeError,
				fmt.Sprintf("operator - needs an int operand, got %s (rule: %s)",
					typeName(operand), RuleTypeError),
				expr.Span)
		}
		return Int(-int64(number)), nil
	default:
		return nil, state.fail(RuleUnsupportedNode,
			fmt.Sprintf("unsupported operator %s (rule: %s)", expr.Op, RuleUnsupportedNode),
			expr.Span)
	}
}

// repeatString materializes `text * count` (T17, S2): count <= 0
// yields the empty string; otherwise the full new length charges
// once against Mem before building, so hostile counts fail closed
// with rule mem-exceeded naming the limit and the need.
func (state *machine) repeatString(span lexer.Span, text string, count int64) (Value, error) {
	if count <= 0 || len(text) == 0 {
		return String(""), nil
	}
	need := int64(len(text)) * count
	if count != 0 && need/count != int64(len(text)) {
		need = int64(^uint64(0) >> 1)
	}
	if err := state.tracker.Alloc(state.ctx, span, need); err != nil {
		return nil, err
	}
	return String(strings.Repeat(text, int(count))), nil
}

// kind, and compounds deeply by value (T11, S2). Lists and dicts are
// immutable trees — no cycles possible — so reflect.DeepEqual is
// deterministic. Functions compare by definition-event identity (never
// a refusal, so `==` stays total and prevuelo needs no new rule).
// Cross-kind pairs are unequal (so != holds).
func valuesEqual(left, right Value) bool {
	switch first := left.(type) {
	case Int:
		second, ok := right.(Int)
		return ok && first == second
	case String:
		second, ok := right.(String)
		return ok && first == second
	case Bool:
		second, ok := right.(Bool)
		return ok && first == second
	case Nil:
		_, ok := right.(Nil)
		return ok
	case Func:
		second, ok := right.(Func)
		return ok && first.ID == second.ID
	case List:
		second, ok := right.(List)
		return ok && reflect.DeepEqual([]Value(first), []Value(second))
	case Dict:
		second, ok := right.(Dict)
		return ok && reflect.DeepEqual(map[string]Value(first), map[string]Value(second))
	default:
		return false
	}
}
