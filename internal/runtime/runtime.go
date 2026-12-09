// Package runtime is the T7 tree-walking evaluator over checked ASTs
// (S1,S6): it runs programs that passed checker.Check, spending one
// budget step per evaluated AST node and honoring context cancellation
// as the wall-clock bound. Calls resolve only through the same allow
// hook the checker uses (nil opens all, mirroring Check); a denied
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
// an allowed call evaluates its args left to right and yields nil —
// host-function dispatch arrives with Astrin compat (T11), so calls
// prove gating and step accounting, not effects. Binary && and ||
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
	"context"
	"errors"
	"fmt"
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
	RuleNotIterable     = "not-iterable"
	RuleCondNotBool     = "condition-not-bool"
	RuleTypeError       = "type-error"
	RuleDivByZero       = "division-by-zero"
	RuleIntOutOfRange   = "int-out-of-range"
	RuleUnsupportedNode = "unsupported-node"
	RuleUndefinedName   = "undefined-name"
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

// spanPos projects a byte span to its error position. Line/column are
// a single-line projection (line 1, column offset+1): evaluation holds
// no source text, so only offset and span are exact — the same
// projection checker.Check uses.
func spanPos(span lexer.Span) lexer.Pos {
	return lexer.Pos{Offset: span.Start, Line: 1, Column: span.Start + 1}
}

func fail(rule, msg string, span lexer.Span) *Error {
	return &Error{Rule: rule, Msg: msg, Pos: spanPos(span), Span: span}
}

// printBuiltin is the single output builtin (T9): print(arg) appends
// the rendered argument to the sink and yields nil. It is one name,
// not a registry — general host-function dispatch waits for S5
// post-MVP and is untouched here.
const printBuiltin = "print"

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
func renderValue(value Value) string {
	switch typed := value.(type) {
	case Int:
		return strconv.FormatInt(int64(typed), 10)
	case Bool:
		if bool(typed) {
			return "true"
		}
		return "false"
	case Nil:
		return "nil"
	case String:
		return string(typed)
	default:
		return "unknown"
	}
}

// Value is a T7 runtime value: Int, String, Bool, or Nil.
type Value interface {
	valueNode()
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

// Nil is the nil value.
type Nil struct{}

func (Nil) valueNode() {}

// typeName reports the T7 type of a value for diagnostics.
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
	default:
		return "unknown"
	}
}

// machine holds the per-Run evaluation state: the quota tracker,
// the allow hook, the live for-bindings, and the print sink (prints
// accumulate rendered args in order; the emission joins them with the
// rendered final value). Evaluation is single-threaded by
// construction; the machine is never shared.
type machine struct {
	ctx     context.Context
	tracker *budget.Tracker
	allow   func(string) bool
	bound   map[string]Value
	prints  []string
}

// memCostOf returns the fixed T8 charge for entering node: the value
// bytes a leaf materializes, or one frame per Block level. Interior
// nodes cost 0 here — their allocations (concat results, for-bindings)
// charge at their creation point, after their own Step.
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
	default:
		return 0
	}
}

// decodedLen counts the decoded bytes of a raw string literal without
// allocating: it mirrors the evalString scan, so the pre-charge in
// memCostOf covers the make/append below byte for byte.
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
// its canonical trace artifact (S7). It pre-flights with
// checker.Check under the same allow hook (a nil prog yields Nil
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
func Run(ctx context.Context, src string, prog *parser.Program, allow func(string) bool, limit budget.Budget) (Result, trace.Trace, error) {
	fail := func(res Result, tracker *budget.Tracker, err error) (Result, trace.Trace, error) {
		var steps int
		var mem int64
		var out int
		if tracker != nil {
			steps, mem, out = tracker.UsedSteps(), tracker.UsedMem(), tracker.UsedOut()
		}
		return res, trace.Emit(src, steps, mem, out, "", false, outcomeOf(err)), err
	}
	if prog == nil {
		return Result{Value: Nil{}}, trace.Emit(src, 0, 0, 0, "", false, trace.OutcomeOK), nil
	}
	if limit.Wall > 0 {
		var stop context.CancelFunc
		ctx, stop = context.WithTimeout(ctx, limit.Wall)
		defer stop()
	}
	if err := checker.Check(prog, allow); err != nil {
		return fail(Result{}, nil, err)
	}
	state := &machine{
		ctx:     ctx,
		tracker: budget.New(limit),
		allow:   allow,
		bound:   make(map[string]Value),
	}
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
	emission.WriteString(renderValue(value))
	full := emission.String()
	if err := state.tracker.AddOut(state.ctx, prog.Span, len(full)); err != nil {
		return fail(Result{}, state.tracker, err)
	}
	bounded, truncated := Bound(full)
	res := Result{Value: value, Output: bounded, Truncated: truncated}
	return res, trace.Emit(src,
		state.tracker.UsedSteps(), state.tracker.UsedMem(), state.tracker.UsedOut(),
		bounded, truncated, trace.OutcomeOK), nil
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
	default:
		// Fail closed: future AST nodes must opt into evaluation.
		// Unreachable today — the switch is exhaustive over the T7
		// grammar — so a new node errors loudly here instead of
		// running silently.
		return nil, fail(RuleUnsupportedNode,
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
		return nil, fail(RuleCondNotBool,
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

func (state *machine) evalFor(stmt *parser.ForStmt) (Value, error) {
	iter, err := state.evalNode(stmt.Iter)
	if err != nil {
		return nil, err
	}
	total, ok := iter.(Int)
	if !ok {
		return nil, fail(RuleNotIterable,
			fmt.Sprintf("for iterable must be int, got %s (rule: %s)", typeName(iter), RuleNotIterable),
			stmt.Iter.NodeSpan())
	}
	name := stmt.Var.Name
	previous, hadPrevious := state.bound[name]
	result := Value(Nil{})
	for counter := int64(0); counter < int64(total); counter++ {
		// Every iteration writes a fresh binding: charge len(name)
		// plus the map-entry overhead. The restore below reuses the
		// entry and charges nothing.
		if err := state.tracker.Alloc(state.ctx, stmt.Var.Span, int64(len(name))+budget.BindingOverhead); err != nil {
			return nil, err
		}
		state.bound[name] = Int(counter)
		body, err := state.evalNode(stmt.Body)
		if err != nil {
			return nil, err
		}
		result = body
	}
	if hadPrevious {
		state.bound[name] = previous
	} else {
		delete(state.bound, name)
	}
	return result, nil
}

// evalCall gates the callee through allow (nil opens all, mirroring
// Check), then dispatches: print evaluates its single arg and appends
// the render to the sink, yielding nil; any other allowed call
// evaluates its args left to right for their steps and yields nil.
// T9 has no host-function registry, so non-print calls prove gating,
// not effects. The gate duplicates the pre-flight by design — eval
// never trusts the caller to have checked.
func (state *machine) evalCall(call *parser.CallExpr) (Value, error) {
	name := call.Func.Name
	if state.allow != nil && !state.allow(name) {
		return nil, fail(RuleUnboundCallable,
			fmt.Sprintf("unbound callable %q (rule: %s)", name, RuleUnboundCallable),
			call.Func.Span)
	}
	if name == printBuiltin {
		if len(call.Args) != 1 {
			return nil, fail(RuleTypeError,
				fmt.Sprintf("print needs exactly 1 argument, got %d (rule: %s)", len(call.Args), RuleTypeError),
				call.Span)
		}
		rendered, err := state.evalNode(call.Args[0])
		if err != nil {
			return nil, err
		}
		state.prints = append(state.prints, renderValue(rendered))
		return Nil{}, nil
	}
	for _, arg := range call.Args {
		if _, err := state.evalNode(arg); err != nil {
			return nil, err
		}
	}
	return Nil{}, nil
}

func (state *machine) evalIdent(ident *parser.Ident) (Value, error) {
	value, ok := state.bound[ident.Name]
	if !ok {
		return nil, fail(RuleUndefinedName,
			fmt.Sprintf("undefined name %q (rule: %s)", ident.Name, RuleUndefinedName),
			ident.Span)
	}
	return value, nil
}

func (state *machine) evalInt(lit *parser.IntLit) (Value, error) {
	number, err := strconv.ParseInt(lit.Value, 10, 64)
	if err != nil {
		return nil, fail(RuleIntOutOfRange,
			fmt.Sprintf("integer %q out of range (rule: %s)", lit.Value, RuleIntOutOfRange),
			lit.Span)
	}
	return Int(number), nil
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
		switch raw[idx] {
		case '\\':
			decoded = append(decoded, '\\')
		case '"':
			decoded = append(decoded, '"')
		case 'n':
			decoded = append(decoded, '\n')
		case 't':
			decoded = append(decoded, '\t')
		case 'r':
			decoded = append(decoded, '\r')
		default:
			// Defensive: the lexer rejects every other escape, so
			// this arm cites the lexer as its producer and carries
			// no direct pin.
			return nil, fail(RuleTypeError,
				fmt.Sprintf("invalid string escape (rule: %s)", RuleTypeError),
				lit.Span)
		}
	}
	return String(decoded), nil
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
		return nil, fail(RuleTypeError,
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
		return nil, fail(RuleTypeError,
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
	first, ok := left.(Int)
	if !ok {
		return nil, fail(RuleTypeError,
			fmt.Sprintf("operator %s needs int operands, got %s (rule: %s)",
				expr.Op, typeName(left), RuleTypeError),
			expr.Span)
	}
	second, ok := right.(Int)
	if !ok {
		return nil, fail(RuleTypeError,
			fmt.Sprintf("operator %s needs int operands, got %s (rule: %s)",
				expr.Op, typeName(right), RuleTypeError),
			expr.Span)
	}
	return applyIntOp(expr, int64(first), int64(second))
}

// applyIntOp is the pure integer kernel: arithmetic with fail-closed
// division, plus order comparisons.
func applyIntOp(expr *parser.BinaryExpr, first, second int64) (Value, error) {
	switch expr.Op {
	case lexer.Plus:
		return Int(first + second), nil
	case lexer.Minus:
		return Int(first - second), nil
	case lexer.Star:
		return Int(first * second), nil
	case lexer.Slash, lexer.Percent:
		if second == 0 {
			return nil, fail(RuleDivByZero,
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
		return nil, fail(RuleUnsupportedNode,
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
			return nil, fail(RuleTypeError,
				fmt.Sprintf("operator ! needs a bool operand, got %s (rule: %s)",
					typeName(operand), RuleTypeError),
				expr.Span)
		}
		return Bool(!bool(guard)), nil
	case lexer.Minus:
		number, ok := operand.(Int)
		if !ok {
			return nil, fail(RuleTypeError,
				fmt.Sprintf("operator - needs an int operand, got %s (rule: %s)",
					typeName(operand), RuleTypeError),
				expr.Span)
		}
		return Int(-int64(number)), nil
	default:
		return nil, fail(RuleUnsupportedNode,
			fmt.Sprintf("unsupported operator %s (rule: %s)", expr.Op, RuleUnsupportedNode),
			expr.Span)
	}
}

// valuesEqual compares T7 values: same-kind scalars by value, nil by
// identity of kind, and cross-kind pairs as unequal (so != holds).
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
	default:
		return false
	}
}
