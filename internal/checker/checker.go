// Package checker rejects unbound names before evaluation with typed
// rule errors: every rejection names its rule and carries the exact
// source span. Check verifies name resolution (rules undefined-name,
// unbound-callable, out-of-scope), static call shape against the host
// registry (rules arity-mismatch for the argument count, type-error
// for a statically known argument of the wrong type), and host wiring
// (rule host-failure for an implementation without a signature), and
// nothing more.
//
// The host builds one Host per execution (no globals): Allow gates
// callees (a nil Allow permits every callee — open by default, the
// host allowlist narrows it at integration) and Sigs carries the
// static signatures. A zero Host is open-all with no signatures,
// preserving the historical nil-allow semantics. T11 nodes (ListLit,
// DictLit, IndexExpr) pass through with no new rules: elements,
// values and index walk in source order with the same scope, dict
// keys are string literals needing no binding; len/print arity of 1
// is pinned here (language builtins, not registry entries).
// A for variable is bound only in its Body — the Iter is checked first,
// against the enclosing scope, since it evaluates before the binding
// takes effect at runtime. Referencing the variable after its
// statement — or shadowing an enclosing live binding with a nested for
// of the same name — is a positioned out-of-scope error, never silent. Int, string, bool, and nil literals need no binding.
// Reserved words never reach this package (the parser rejects them).
// Unknown future node types fail closed (rule unsupported-node):
// unreachable by construction today — the switch below is exhaustive
// and Stmt cannot be implemented outside the parser package — so a
// new node type without a case errors loudly instead of passing
// silently. A registered implementation (Host.Impls) dispatches at
// runtime through the same gate (S5-exec): an allowed call invokes
// its provider and yields the returned value; an allowed call to a
// known tool (with a Sig) but no implementation fails closed with
// rule host-failure, never a silent nil; unknown names stay
// allow-gated exactly like T14.
//
// Positions are real lines and columns resolved through
// prog.Source (the shared lexer.LineTable): offsets and spans stay
// byte-exact on multi-line programs, and line/column name the true
// line and the byte column from its start.
//
// Only the standard library is used.
package checker

import (
	"context"
	"fmt"
	"sort"

	"github.com/Seinra/ariadne/internal/lexer"
	"github.com/Seinra/ariadne/internal/parser"
)

// Rule names carried by Error.Rule.
const (
	RuleUndefinedName   = "undefined-name"
	RuleUnboundCallable = "unbound-callable"
	RuleOutOfScope      = "out-of-scope"
	RuleUnsupportedNode = "unsupported-node"
	// RuleArityMismatch is the T14 static arity refusal (S4): the
	// call passes a count outside the registered Sig range. The
	// message names the callee plus the expected and received counts.
	RuleArityMismatch = "arity-mismatch"
	// RuleTypeError is the existing wrong-type rule, reused for a
	// statically known argument of the wrong Sig type (that is
	// exactly what it means). The message names the callee, the
	// parameter, and both types.
	RuleTypeError = "type-error"
	// RuleHostFailure is the T18 host-fault refusal (S4): one rule
	// for host faults in both phases — Check uses it for an
	// implementation without a signature (host wiring bug), and the
	// runtime dispatch uses it for an implementation that fails or
	// is missing. The message names the tool plus the cause, never
	// the inputs (which may carry secrets).
	RuleHostFailure = "host-failure"
)

// lenBuiltin and printBuiltin are the two language builtins (never
// registry entries): their arity of 1 is pinned here, their operand
// types stay runtime-owned. Calls through these names never consult
// Sigs, even if the host registers one under the same name.
const (
	lenBuiltin   = "len"
	printBuiltin = "print"
	// rangeBuiltin is the third language builtin (T17, S2):
	// range(stop) / range(start, stop) / range(start, stop, step)
	// builds the Starlark-style integer list. Arity 1..3 is pinned
	// here (never a registry entry); operand types stay
	// runtime-owned, like len.
	rangeBuiltin = "range"
)

// ValType is a static argument type in the host registry. It mirrors
// the Astrin value kinds the host already trades in: int, str, bool,
// nil, list and dict name Ariadne values; any accepts every known
// type; float is unpassable — no Ariadne value satisfies it, so a
// float parameter always refuses a statically known argument with a
// clear type-error (unknown arguments still skip, never false-positive).
type ValType string

// Static value kinds carried by Sig parameters.
const (
	ValInt   ValType = "int"
	ValStr   ValType = "str"
	ValBool  ValType = "bool"
	ValNil   ValType = "nil"
	ValList  ValType = "list"
	ValDict  ValType = "dict"
	ValFloat ValType = "float"
	ValAny   ValType = "any"
)

// Param is one named, typed host-function parameter. Required marks
// the execute-style split: leading required parameters fix the
// minimum, trailing optional ones extend to the maximum, so the
// accepted arity is the range [requiredCount, totalCount].
type Param struct {
	Name     string
	Type     ValType
	Required bool
}

// Sig is the static signature of one host function: its named,
// typed parameters in positional order.
type Sig struct {
	Params []Param
}

// minArgs counts the required parameters: the range floor.
func (sig Sig) minArgs() int {
	count := 0
	for _, param := range sig.Params {
		if param.Required {
			count++
			continue
		}
		break
	}
	return count
}

// maxArgs is the total parameter count: the range ceiling.
func (sig Sig) maxArgs() int {
	return len(sig.Params)
}

// FuncParam is one checked `def` parameter: the name plus whether a
// default was given. Parameter types stay unknown (defaults may be
// any value), so def calls check shape only — never arg types.
type FuncParam struct {
	Name     string
	Required bool
}

// FuncSig is the checked signature of a `def` in scope: parameter
// names in order with their required flags.
type FuncSig struct {
	Params []FuncParam
}

// Host is the single per-execution host description (no globals):
// Allow gates callees (nil opens all), Sigs carries the static
// signatures keyed by callee name, and Impls carries the runnable
// implementations keyed by the same names. A callee with no entry is not
// statically arity-checkable — it stays a runtime gate (allow
// decides), yielding nil when allowed, exactly like T14. A callee
// with a Sig but no Impl fails closed at dispatch with rule
// host-failure, never a silent nil. An Impl with no Sig is a host
// wiring bug and fails closed in Check with the same rule, before
// any program check runs. A zero Host is open-all with no signatures
// and no implementations, preserving the historical nil-allow semantics.
type Host struct {
	Allow func(name string) bool
	Sigs  map[string]Sig
	Impls map[string]Provider
}

// Value is the host-seam data view (T18, S5): every runtime value
// type implements it through the HostValue marker, so providers
// receive and return the same concrete values evaluation uses —
// never pointers, handles, or Go natives. A provider returning a
// foreign implementation (anything but the runtime data values)
// refuses at dispatch with rule host-failure: the seam is data-only.
type Value interface {
	HostValue()
}

// Provider is one host-tool implementation (T18, S5): the Go func
// behind a registry name. It runs synchronously inside the
// dispatching Run, receiving the run context (cancelable through the
// Wall bound — honoring it is the wall-clock contract), the
// positional args left to right, and the keyword args by name. It
// returns a data-only value (Int, String, Bool, Nil, List, Dict —
// never Func) or an error, which the dispatch maps to a typed
// host-failure naming the tool plus the cause, never the inputs.
type Provider func(ctx context.Context, args []Value, kwargs map[string]Value) (Value, error)

// Weave tool names: the bare-name bindings of Astrin's tools.*
// namespace (internal/weave/seam.go). Dotted calls never parse in
// Ariadne, so weave scripts address these four by bare name.
const (
	ToolDomains  = "domains"
	ToolManifest = "manifest"
	ToolSchema   = "schema"
	ToolExecute  = "execute"
)

// WeaveSigs returns the static signatures of the four chain-weave
// tools, mirroring the Astrin mirror (internal/weave/seam.go):
// domains() takes no arguments; manifest(capability) and
// schema(tool) each take one required string; execute(tool, input?)
// takes one required string plus one optional dict, like the
// Starlark `input?` it mirrors. A fresh map every call: callers
// may narrow Allow without aliasing a shared registry.
func WeaveSigs() map[string]Sig {
	return map[string]Sig{
		ToolDomains: {},
		ToolManifest: {Params: []Param{
			{Name: "capability", Type: ValStr, Required: true},
		}},
		ToolSchema: {Params: []Param{
			{Name: "tool", Type: ValStr, Required: true},
		}},
		ToolExecute: {Params: []Param{
			{Name: "tool", Type: ValStr, Required: true},
			{Name: "input", Type: ValDict, Required: false},
		}},
	}
}

// Error is a positioned checker rejection naming its rule (S4 shape).
type Error struct {
	Rule string
	Msg  string
	Pos  lexer.Pos
	Span lexer.Span
}

// Error implements error.
func (e *Error) Error() string {
	return fmt.Sprintf("checker: %s at line %d column %d (offset %d) (rule: %s)",
		e.Msg, e.Pos.Line, e.Pos.Column, e.Pos.Offset, e.Rule)
}

// Check rejects unbound names and statically misshapen calls in prog,
// returning nil when prog is clean. It validates the host registry
// first (fail-closed on host bugs, before any program check), then
// walks the program in source order, gating every callee; a callee
// with no Sigs entry skips static shape checking. The first fault in
// source order wins. A nil program checks clean.
func Check(prog *parser.Program, host Host) error {
	lines, span := lexer.NewLineTable(""), lexer.Span{}
	if prog != nil {
		lines, span = lexer.NewLineTable(prog.Source), prog.Span
	}
	if err := validateRegistry(host, lines, span); err != nil {
		return err
	}
	if err := validateImpls(host, lines, span); err != nil {
		return err
	}
	if prog == nil {
		return nil
	}
	scope := &scope{
		bound:     make(map[string]bool),
		boundType: make(map[string]ValType),
		declared:  make(map[string]bool),
		vars:      make(map[string]bool),
		funcs:     make(map[string]FuncSig),
		host:      host,
		lines:     lines,
	}
	for _, stmt := range prog.Stmts {
		if err := scope.checkNode(stmt); err != nil {
			return err
		}
	}
	return nil
}

// validateRegistry fails closed on a host bug before any program
// check runs (R2-002): a Sig whose params interleave an optional
// before a required one has no well-defined arity range (minArgs
// counts leading required params), so the registry itself is refused with
// rule arity-mismatch naming the Sig and both params. Keys walk in
// sorted order so two bad Sigs always report the same one first.
func validateRegistry(host Host, lines lexer.LineTable, span lexer.Span) error {
	names := make([]string, 0, len(host.Sigs))
	for name := range host.Sigs {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		var optional string
		seenOptional := false
		for _, param := range host.Sigs[name].Params {
			if !param.Required {
				if !seenOptional {
					optional, seenOptional = param.Name, true
				}
				continue
			}
			if seenOptional {
				return &Error{
					Rule: RuleArityMismatch,
					Msg:  fmt.Sprintf("invalid registry: sig %q places required param %q after optional param %q", name, param.Name, optional),
					Pos:  lines.Resolve(span.Start),
					Span: span,
				}
			}
		}
	}
	return nil
}

// validateImpls fails closed on a host wiring bug before any program
// check runs (T18, S5): every Impls entry needs a Sigs entry fixing
// its static shape — dispatch trusts the checked shape, so an
// implementation without a signature has no contract to run under.
// Keys walk in sorted order so two bad entries always report the
// same one first (mirroring validateRegistry). The refusal uses
// rule host-failure: the same rule runtime dispatch uses for an
// implementation that fails — one rule for host faults in both phases.
func validateImpls(host Host, lines lexer.LineTable, span lexer.Span) error {
	names := make([]string, 0, len(host.Impls))
	for name := range host.Impls {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if _, ok := host.Sigs[name]; !ok {
			return &Error{
				Rule: RuleHostFailure,
				Msg:  fmt.Sprintf("invalid registry: impl %q has no signature (rule: %s)", name, RuleHostFailure),
				Pos:  lines.Resolve(span.Start),
				Span: span,
			}
		}
	}
	return nil
}

// scope tracks live for-bindings (bound) plus every for name declared
// so far (declared) to tell use-outside-body (out-of-scope) apart from
// never-bound (undefined-name). vars holds every `=`-assigned name
// (T17): assignment defines the name in the current scope from that
// statement onward, sequentially — use-before-assign stays
// undefined-name, reassignment needs no rule. host is the
// per-execution registry; lines resolves every position through
// prog.Source.
type scope struct {
	parent    *scope
	bound     map[string]bool
	boundType map[string]ValType
	declared  map[string]bool
	vars      map[string]bool
	funcs     map[string]FuncSig
	host      Host
	lines     lexer.LineTable
}

// child opens a nested lexical scope (T17): comprehension clauses
// and def bodies bind here, so their names never leak outward.
// Lookup still walks the whole chain — inner code sees outer names.
func (s *scope) child() *scope {
	return &scope{
		parent:    s,
		bound:     make(map[string]bool),
		boundType: make(map[string]ValType),
		declared:  make(map[string]bool),
		vars:      make(map[string]bool),
		funcs:     make(map[string]FuncSig),
		host:      s.host,
		lines:     s.lines,
	}
}

// lookupBound walks the chain for a live for-binding. Bound and
// type-known are separate: a variable may bind with no static type
// (unknown iterable), which still counts as bound for scope but
// skips arg-type checking instead of refusing.
func (s *scope) lookupBound(name string) (ValType, bool) {
	for scope := s; scope != nil; scope = scope.parent {
		if scope.bound[name] {
			typ, ok := scope.boundType[name]
			if !ok {
				return "", true
			}
			return typ, true
		}
	}
	return "", false
}

// resolve reports whether a name is bound in any enclosing scope:
// for-bindings, assigned variables, and defs each shadow everything
// outer at their own level.
func (s *scope) resolve(name string) bool {
	for scope := s; scope != nil; scope = scope.parent {
		if scope.bound[name] || scope.vars[name] {
			return true
		}
		if _, ok := scope.funcs[name]; ok {
			return true
		}
	}
	return false
}

// lookupFunc walks the chain for a `def` signature.
func (s *scope) lookupFunc(name string) (FuncSig, bool) {
	for scope := s; scope != nil; scope = scope.parent {
		if sig, ok := scope.funcs[name]; ok {
			return sig, true
		}
	}
	return FuncSig{}, false
}

// lookupDeclared walks the chain for an expired for name.
func (s *scope) lookupDeclared(name string) bool {
	for scope := s; scope != nil; scope = scope.parent {
		if scope.declared[name] {
			return true
		}
	}
	return false
}

// checkComp checks a list/dict comprehension (T17, S2) in a child
// scope: the first iterable evaluates against the enclosing scope
// (it runs before any binding takes effect), each later iterable
// sees every earlier binding, each `if` sees its own and every
// earlier `for`, and the element (plus the dict key) sees them all.
// Bindings never leak: the child scope is discarded, so comp names
// stay undefined outside — shadowing a live outer for-binding
// refuses exactly like a nested `for`.
func (s *scope) checkComp(elem, key parser.Expr, clauses []*parser.CompClause) error {
	inner := s.child()
	for _, clause := range clauses {
		name := clause.Var.Name
		if _, ok := inner.lookupBound(name); ok {
			return inner.fail(RuleOutOfScope,
				fmt.Sprintf("out of scope %q shadows an enclosing for binding", name),
				clause.Var.Span)
		}
		if err := inner.checkExpr(clause.Iter); err != nil {
			return err
		}
		inner.declared[name] = true
		inner.bound[name] = true
		if elemType, ok := forElemType(clause.Iter); ok {
			inner.boundType[name] = elemType
		}
		if clause.If != nil {
			if err := inner.checkExpr(clause.If); err != nil {
				return err
			}
		}
	}
	if key != nil {
		if err := inner.checkExpr(key); err != nil {
			return err
		}
	}
	return inner.checkExpr(elem)
}

func (s *scope) spanPos(span lexer.Span) lexer.Pos {
	return s.lines.Resolve(span.Start)
}

func (s *scope) fail(rule, msg string, span lexer.Span) *Error {
	return &Error{Rule: rule, Msg: msg, Pos: s.spanPos(span), Span: span}
}

// checkNode is the generic node visitor for both statement and
// expression positions; checkExpr is the expression entry point and
// forwards here. All scope invariants live in this one walk.
func (s *scope) checkNode(stmt parser.Stmt) error {
	switch node := stmt.(type) {
	case *parser.Block:
		for _, inner := range node.Stmts {
			if err := s.checkNode(inner); err != nil {
				return err
			}
		}
		return nil
	case *parser.IfStmt:
		if err := s.checkExpr(node.Cond); err != nil {
			return err
		}
		if err := s.checkNode(node.Then); err != nil {
			return err
		}
		if node.Else != nil {
			if err := s.checkNode(node.Else); err != nil {
				return err
			}
		}
		return nil
	case *parser.ForStmt:
		return s.checkFor(node)
	case *parser.CallExpr:
		return s.checkCall(node)
	case *parser.AssignStmt:
		return s.checkAssign(node)
	case *parser.DefStmt:
		return s.checkDef(node)
	case *parser.Ident:
		return s.checkIdent(node)
	case *parser.IntLit:
		return nil
	case *parser.StringLit:
		return nil
	case *parser.BoolLit:
		return nil
	case *parser.NilLit:
		return nil
	case *parser.BinaryExpr:
		if err := s.checkExpr(node.Left); err != nil {
			return err
		}
		return s.checkExpr(node.Right)
	case *parser.UnaryExpr:
		return s.checkExpr(node.Operand)
	case *parser.ListLit:
		// T11 passthrough (S3): elements share the enclosing scope,
		// checked left to right; no binding, no new rule.
		for _, elem := range node.Elems {
			if err := s.checkExpr(elem); err != nil {
				return err
			}
		}
		return nil
	case *parser.ListComp:
		return s.checkComp(node.Elem, nil, node.Clauses)
	case *parser.DictLit:
		// T11 passthrough (S3): keys are string literals needing no
		// binding; values share the enclosing scope in source order.
		for _, val := range node.Values {
			if err := s.checkExpr(val); err != nil {
				return err
			}
		}
		return nil
	case *parser.DictComp:
		return s.checkComp(node.Value, node.Key, node.Clauses)
	case *parser.IndexExpr:
		// T11 passthrough (S3): base then index, source order.
		if err := s.checkExpr(node.Base); err != nil {
			return err
		}
		return s.checkExpr(node.Index)
	default:
		// Fail closed: future AST nodes must opt into checking.
		// Unreachable today (the switch is exhaustive); a new node
		// without a case errors loudly here — caught by that node's
		// own checker test — instead of passing silently.
		return s.fail(RuleUnsupportedNode,
			fmt.Sprintf("unsupported node %T", stmt),
			stmt.NodeSpan())
	}
}

func (s *scope) checkExpr(expr parser.Expr) error {
	return s.checkNode(expr)
}

// checkFor binds Var in Body only: Iter is checked first, against the
// enclosing scope, because it evaluates before the binding takes
// effect at runtime. Shadowing an outer live binding is a positioned
// out-of-scope error at the inner Var.
func (s *scope) checkFor(stmt *parser.ForStmt) error {
	name := stmt.Var.Name
	if s.bound[name] {
		return s.fail(RuleOutOfScope,
			fmt.Sprintf("out of scope %q shadows an enclosing for binding", name),
			stmt.Var.Span)
	}
	if err := s.checkExpr(stmt.Iter); err != nil {
		return err
	}
	s.declared[name] = true
	s.bound[name] = true
	if elem, ok := forElemType(stmt.Iter); ok {
		s.boundType[name] = elem
	}
	defer delete(s.bound, name)
	defer delete(s.boundType, name)
	return s.checkNode(stmt.Body)
}

// forElemType infers the static element type of a `for` iterable
// (T17): int ranges yield int, list literals yield their uniform
// literal type, dict literals yield str (keys). Anything else carries
// no static type — the variable still binds, it just skips arg-type
// checking instead of risking a false positive.
func forElemType(iter parser.Expr) (ValType, bool) {
	switch node := iter.(type) {
	case *parser.IntLit:
		return ValInt, true
	case *parser.DictLit:
		return ValStr, true
	case *parser.ListLit:
		if len(node.Elems) == 0 {
			return "", false
		}
		first, ok := literalType(node.Elems[0])
		if !ok {
			return "", false
		}
		for _, elem := range node.Elems[1:] {
			if typ, ok := literalType(elem); !ok || typ != first {
				return "", false
			}
		}
		return first, true
	default:
		return "", false
	}
}

// literalType resolves the static type of a literal-only expression:
// scalars and compounds by kind, never idents or calls (their types
// depend on bindings the checker tracks elsewhere).
func literalType(expr parser.Expr) (ValType, bool) {
	switch expr.(type) {
	case *parser.IntLit:
		return ValInt, true
	case *parser.StringLit:
		return ValStr, true
	case *parser.BoolLit:
		return ValBool, true
	case *parser.NilLit:
		return ValNil, true
	case *parser.ListLit:
		return ValList, true
	case *parser.DictLit:
		return ValDict, true
	default:
		return "", false
	}
}

// checkCall gates the callee through Allow, then checks static shape:
// len/print pin arity 1 as language builtins (never registry entries),
// a registered Sig pins the count range plus the statically known
// argument types, and a callee with no entry stays a runtime gate —
// its args still walk in source order. The gate duplicates the
// runtime's by design: evaluation never trusts the caller to have
// checked. Arity is pure AST shape, so it reports before descending
// into the args (mirroring eval, which checks counts before values).
func (s *scope) checkCall(call *parser.CallExpr) error {
	name := call.Func.Name
	if s.host.Allow != nil && !s.host.Allow(name) {
		return s.fail(RuleUnboundCallable,
			fmt.Sprintf("unbound callable %q", name),
			call.Func.Span)
	}
	if name == lenBuiltin || name == printBuiltin {
		if len(call.Kwargs) > 0 {
			return s.fail(RuleTypeError,
				fmt.Sprintf("type error for %q: builtin takes positional arguments only", name),
				call.Kwargs[0].Name.Span)
		}
		if len(call.Args) != 1 {
			return s.fail(RuleArityMismatch,
				fmt.Sprintf("arity mismatch %q: expects 1 argument, got %d", name, len(call.Args)),
				call.Span)
		}
	} else if name == rangeBuiltin {
		// T17: range takes 1-3 positional ints. Shape first
		// (arity-mismatch), then statically known non-int args
		// (type-error); unknown args skip, never false-positive.
		if len(call.Kwargs) > 0 {
			return s.fail(RuleTypeError,
				fmt.Sprintf("type error for %q: builtin takes positional arguments only", name),
				call.Kwargs[0].Name.Span)
		}
		if len(call.Args) < 1 || len(call.Args) > 3 {
			return s.fail(RuleArityMismatch,
				fmt.Sprintf("arity mismatch %q: expects 1-3 arguments, got %d", name, len(call.Args)),
				call.Span)
		}
		for _, arg := range call.Args {
			if err := s.checkExpr(arg); err != nil {
				return err
			}
		}
		for _, arg := range call.Args {
			if typ, ok := s.staticType(arg); ok && typ != ValInt {
				return s.fail(RuleTypeError,
					fmt.Sprintf("type error for %q: args must be int, got %s", name, typ),
					arg.NodeSpan())
			}
		}
		return nil
	} else if sig, ok := s.lookupFunc(name); ok {
		// T17: `def` calls match positionals plus keywords by
		// name. Shape first (mirroring eval), then every
		// provided argument walks in source order; parameter
		// types stay unknown, so no arg-type check follows.
		matched, err := s.matchDefCall(call, sig)
		if err != nil {
			return err
		}
		for _, arg := range matched {
			if arg == nil {
				continue
			}
			if err := s.checkExpr(arg); err != nil {
				return err
			}
		}
		return nil
	} else if s.resolve(name) {
		// Known non-callable: calling a variable or a loop
		// binding refuses in prevuelo (rule type-error) instead
		// of yielding nil at eval. Unknown names stay
		// allow-gated — S5 dispatch owns them, never this rule.
		return s.fail(RuleTypeError,
			fmt.Sprintf("type error: %q is not callable", name),
			call.Func.Span)
	} else if sig, ok := s.host.Sigs[name]; ok {
		return s.checkHostCall(call, sig)
	}
	for _, arg := range call.Args {
		if err := s.checkExpr(arg); err != nil {
			return err
		}
	}
	for _, kw := range call.Kwargs {
		if err := s.checkExpr(kw.Value); err != nil {
			return err
		}
	}
	// Types last: the walk above already pinned every scope fault,
	// so an unbound name never masks as (or behind) a type-error.
	// len/print keep runtime-owned operand types — no static check.
	if sig, ok := s.host.Sigs[name]; ok && name != lenBuiltin && name != printBuiltin {
		if err := s.checkArgTypes(call, sig); err != nil {
			return err
		}
	}
	return nil
}

// expectation renders the accepted range for an arity refusal: one
// number for exact counts, min-max for optional tails.
func (sig Sig) expectation() string {
	if sig.minArgs() == sig.maxArgs() {
		return fmt.Sprintf("%d argument%s", sig.maxArgs(), plural(sig.maxArgs()))
	}
	return fmt.Sprintf("%d-%d arguments", sig.minArgs(), sig.maxArgs())
}

func plural(count int) string {
	if count == 1 {
		return ""
	}
	return "s"
}

// checkArgTypes refuses a statically known argument of the wrong Sig
// type (rule type-error, the offending arg span). Conservative
// unknown: every argument must resolve to a known type first — one
// unknown skips the whole call, never a false positive. Known:
// literals by kind, for-bound idents as int, calls as nil by
// contract (len excepted: it returns int, or f(len(x)) wanting int
// would misfire), any other ident as already-reported undefined-name
// (the args walk below still pins it). If-expressions and the rest
// (binary, unary, index) carry no static type and skip.
func (s *scope) checkArgTypes(call *parser.CallExpr, sig Sig) error {
	known := make([]ValType, len(call.Args))
	for idx, arg := range call.Args {
		typ, ok := s.staticType(arg)
		if !ok {
			return nil
		}
		known[idx] = typ
	}
	for idx, arg := range call.Args {
		want := sig.Params[idx].Type
		if want == ValAny || known[idx] == want {
			continue
		}
		return s.fail(RuleTypeError,
			fmt.Sprintf("type error for %q: param %q wants %s, got %s",
				call.Func.Name, sig.Params[idx].Name, want, known[idx]),
			arg.NodeSpan())
	}
	return nil
}

// checkHostCall checks one host-Sig call (T18, S5): shape first
// against the Sig (matchHostCall, positionals plus keywords by
// name — walk-parity with dispatch, which receives both), then every
// provided argument walks in source order, then the statically known
// types check.
func (s *scope) checkHostCall(call *parser.CallExpr, sig Sig) error {
	matched, err := s.matchHostCall(call, sig)
	if err != nil {
		return err
	}
	for _, arg := range call.Args {
		if err := s.checkExpr(arg); err != nil {
			return err
		}
	}
	for _, kw := range call.Kwargs {
		if err := s.checkExpr(kw.Value); err != nil {
			return err
		}
	}
	return s.checkHostArgTypes(call, sig, matched)
}

// matchHostCall resolves positional and keyword arguments against a
// host Sig (T18, S5): positionals fill parameters left to right,
// keywords match by name in any order — the twin of matchDefCall for
// registry tools, keeping check/eval walk-parity now that dispatch
// receives kwargs. Shape faults refuse as arity-mismatch, name faults
// as type-error, exactly like `def`. It returns the argument
// expression per parameter (nil when defaulted).
func (s *scope) matchHostCall(call *parser.CallExpr, sig Sig) ([]parser.Expr, error) {
	if len(call.Args) > len(sig.Params) {
		return nil, s.fail(RuleArityMismatch,
			fmt.Sprintf("arity mismatch %q: expects %s, got %d", call.Func.Name, sig.expectation(), len(call.Args)+len(call.Kwargs)),
			call.Span)
	}
	matched := make([]parser.Expr, len(sig.Params))
	for idx, arg := range call.Args {
		matched[idx] = arg
	}
	for _, kw := range call.Kwargs {
		idx := -1
		for paramIdx, param := range sig.Params {
			if param.Name == kw.Name.Name {
				idx = paramIdx
				break
			}
		}
		if idx < 0 {
			return nil, s.fail(RuleTypeError,
				fmt.Sprintf("type error for %q: unknown parameter %q", call.Func.Name, kw.Name.Name),
				kw.Name.Span)
		}
		if matched[idx] != nil {
			return nil, s.fail(RuleTypeError,
				fmt.Sprintf("type error for %q: duplicate argument %q", call.Func.Name, kw.Name.Name),
				kw.Name.Span)
		}
		matched[idx] = kw.Value
	}
	for idx, param := range sig.Params {
		if param.Required && matched[idx] == nil {
			return nil, s.fail(RuleArityMismatch,
				fmt.Sprintf("arity mismatch %q: expects %s, got %d", call.Func.Name, sig.expectation(), len(call.Args)+len(call.Kwargs)),
				call.Span)
		}
	}
	return matched, nil
}

// checkHostArgTypes refuses a statically known argument of the wrong
// Sig type over a parameter-aligned match (T18, S5): the known-type
// table is checkArgTypes' (literals, for-bound idents, calls as nil
// except len as int), applied to both positional and keyword
// arguments. One unknown skips the whole call, never a false
// positive; defaulted slots (nil) skip.
func (s *scope) checkHostArgTypes(call *parser.CallExpr, sig Sig, matched []parser.Expr) error {
	known := make([]ValType, len(sig.Params))
	seen := make([]bool, len(sig.Params))
	for idx, arg := range matched {
		if arg == nil {
			continue
		}
		typ, ok := s.staticType(arg)
		if !ok {
			return nil
		}
		known[idx], seen[idx] = typ, true
	}
	for idx, param := range sig.Params {
		if !seen[idx] {
			continue
		}
		if param.Type == ValAny || known[idx] == param.Type {
			continue
		}
		return s.fail(RuleTypeError,
			fmt.Sprintf("type error for %q: param %q wants %s, got %s",
				call.Func.Name, param.Name, param.Type, known[idx]),
			matched[idx].NodeSpan())
	}
	return nil
}

// staticType resolves the static type of an argument expression.
// The second result reports whether the type is known: false skips
// the call's type check, never refuses.
func (s *scope) staticType(expr parser.Expr) (ValType, bool) {
	switch node := expr.(type) {
	case *parser.IntLit:
		return ValInt, true
	case *parser.StringLit:
		return ValStr, true
	case *parser.BoolLit:
		return ValBool, true
	case *parser.NilLit:
		return ValNil, true
	case *parser.ListLit:
		return ValList, true
	case *parser.DictLit:
		return ValDict, true
	case *parser.Ident:
		// For-bound idents carry their inferred element type
		// (T17: int for ranges, str for dict keys, uniform
		// literal type for lists) from any enclosing scope.
		// Bound-but-typeless still binds — only a known type
		// flows into arg checks, never an empty refusal.
		if typ, bound := s.lookupBound(node.Name); bound {
			return typ, typ != ""
		}
		return "", false
	case *parser.CallExpr:
		// Allowed calls yield nil by contract (S5-exec parked);
		// len and range are the builtin exceptions with known
		// int and list returns.
		if node.Func.Name == lenBuiltin {
			return ValInt, true
		}
		if node.Func.Name == rangeBuiltin {
			return ValList, true
		}
		return ValNil, true
	default:
		return "", false
	}
}

// checkAssign checks `name = value` (T17, S2): the value is checked
// first, against the enclosing scope, then the name is defined in the
// current scope — at top level that is a global. Assigning to a live
// for-binding keeps the binding (reassignment needs no rule); any
// other name becomes a plain variable from this statement onward.
func (s *scope) checkAssign(stmt *parser.AssignStmt) error {
	if err := s.checkExpr(stmt.Value); err != nil {
		return err
	}
	if !s.bound[stmt.Target.Name] {
		s.vars[stmt.Target.Name] = true
	}
	return nil
}

// checkDef checks `def name(params) { body }` (T17, S2): defaults check
// in the defining scope BEFORE the name binds — they evaluate once at
// definition time, when the function does not exist yet (mirroring
// evalDef), so a default calling the new name resolves through the
// host gate exactly like eval sees it. The name binds next, so
// recursion still resolves in the body; parameters bind as locals in
// a child scope for the body. Redefinition overwrites — functions
// are reassignable like every other binding.
func (s *scope) checkDef(stmt *parser.DefStmt) error {
	sig := FuncSig{Params: make([]FuncParam, 0, len(stmt.Params))}
	for _, param := range stmt.Params {
		sig.Params = append(sig.Params, FuncParam{Name: param.Name.Name, Required: param.Default == nil})
	}
	for _, param := range stmt.Params {
		if param.Default != nil {
			if err := s.checkExpr(param.Default); err != nil {
				return err
			}
		}
	}
	s.funcs[stmt.Name.Name] = sig
	inner := s.child()
	for _, param := range stmt.Params {
		inner.vars[param.Name.Name] = true
	}
	return inner.checkNode(stmt.Body)
}

// matchDefCall resolves positional and keyword arguments against a
// `def` signature (T17): positionals fill parameters left to right,
// keywords match by name in any order. Unknown names, duplicates
// (keyword twice, or keyword for a positionally filled slot), too
// many positionals, and missing required parameters all refuse —
// shape faults as arity-mismatch, name faults as type-error. It
// returns the argument expression per parameter (nil when defaulted).
func (s *scope) matchDefCall(call *parser.CallExpr, sig FuncSig) ([]parser.Expr, error) {
	if len(call.Args) > len(sig.Params) {
		return nil, s.fail(RuleArityMismatch,
			fmt.Sprintf("arity mismatch %q: expects %s, got %d", call.Func.Name, defExpectation(sig), len(call.Args)+len(call.Kwargs)),
			call.Span)
	}
	matched := make([]parser.Expr, len(sig.Params))
	for idx, arg := range call.Args {
		matched[idx] = arg
	}
	for _, kw := range call.Kwargs {
		idx := -1
		for paramIdx, param := range sig.Params {
			if param.Name == kw.Name.Name {
				idx = paramIdx
				break
			}
		}
		if idx < 0 {
			return nil, s.fail(RuleTypeError,
				fmt.Sprintf("type error for %q: unknown parameter %q", call.Func.Name, kw.Name.Name),
				kw.Name.Span)
		}
		if matched[idx] != nil {
			return nil, s.fail(RuleTypeError,
				fmt.Sprintf("type error for %q: duplicate argument %q", call.Func.Name, kw.Name.Name),
				kw.Name.Span)
		}
		matched[idx] = kw.Value
	}
	for idx, param := range sig.Params {
		if param.Required && matched[idx] == nil {
			return nil, s.fail(RuleArityMismatch,
				fmt.Sprintf("arity mismatch %q: expects %s, got %d", call.Func.Name, defExpectation(sig), len(call.Args)+len(call.Kwargs)),
				call.Span)
		}
	}
	return matched, nil
}

// defExpectation renders the accepted range of a `def` signature:
// one number for exact counts, min-max for defaulted tails.
func defExpectation(sig FuncSig) string {
	required := 0
	for _, param := range sig.Params {
		if param.Required {
			required++
			continue
		}
		break
	}
	if required == len(sig.Params) {
		return fmt.Sprintf("%d argument%s", len(sig.Params), plural(len(sig.Params)))
	}
	return fmt.Sprintf("%d-%d arguments", required, len(sig.Params))
}

func (s *scope) checkIdent(ident *parser.Ident) error {
	// Innermost scope first, every binding kind at its own level:
	// a `def` parameter shadows an outer for-binding and vice
	// versa — the chain order decides, never a global priority.
	for scope := s; scope != nil; scope = scope.parent {
		if scope.bound[ident.Name] {
			return nil
		}
		// T17: `=`-assigned names are bound from their statement
		// onward. Assigned names win over stale for-declarations:
		// reassignment after scope exit rebinds instead of
		// reporting out-of-scope.
		if scope.vars[ident.Name] {
			return nil
		}
		if _, ok := scope.funcs[ident.Name]; ok {
			return nil
		}
	}
	if s.lookupDeclared(ident.Name) {
		return s.fail(RuleOutOfScope,
			fmt.Sprintf("out of scope %q", ident.Name),
			ident.Span)
	}
	return s.fail(RuleUndefinedName,
		fmt.Sprintf("undefined name %q", ident.Name),
		ident.Span)
}
