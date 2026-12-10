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
// an allowed call evaluates its args left to right and yields nil —
// host-function dispatch is parked (S5), so calls prove gating and
// step accounting, not effects. Binary && and ||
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
// are impossible and == is deterministic.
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

// List is an ordered value sequence (T11, S2).
type List []Value

func (List) valueNode() {}

// Dict maps string keys to values (T11, S2; Astrin str-keys
// precedent: keys are strings only).
type Dict map[string]Value

func (Dict) valueNode() {}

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
type machine struct {
	ctx     context.Context
	tracker *budget.Tracker
	allow   func(string) bool
	bound   map[string]Value
	prints  []string
	lines   lexer.LineTable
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
		bound:   make(map[string]Value),
		lines:   lines,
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
	case *parser.DictLit:
		return state.evalDict(typed)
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

func (state *machine) evalFor(stmt *parser.ForStmt) (Value, error) {
	iter, err := state.evalNode(stmt.Iter)
	if err != nil {
		return nil, err
	}
	total, ok := iter.(Int)
	if !ok {
		return nil, state.fail(RuleNotIterable,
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
// the render to the sink, yielding nil; len evaluates its single arg
// and yields the count (list elements, string bytes, dict keys)
// without Mem charge (index/len reuse values); any other allowed call
// evaluates its args left to right for their steps and yields nil.
// T14 keeps the two-named-builtin shape with checker-pinned arity 1
// (never registry entries; S5 post-MVP still dispatches nothing).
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
		return nil, state.fail(RuleUndefinedName,
			fmt.Sprintf("undefined name %q (rule: %s)", ident.Name, RuleUndefinedName),
			ident.Span)
	}
	return value, nil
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

var stringEscapes = map[byte]byte{
	'\\': '\\',
	'"':  '"',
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

// valuesEqual compares values: same-kind scalars by value, nil by
// kind, and compounds deeply by value (T11, S2). Lists and dicts are
// immutable trees — no cycles possible — so reflect.DeepEqual is
// deterministic. Cross-kind pairs are unequal (so != holds).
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
