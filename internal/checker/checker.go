// Package checker rejects unbound names before evaluation with typed
// rule errors: every rejection names its rule and carries the exact
// source span. Check verifies name resolution (rules undefined-name,
// unbound-callable, out-of-scope), static call shape against the host
// registry (rules arity-mismatch for the argument count, type-error
// for a statically known argument of the wrong type), and nothing more.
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
// silently. Host-function dispatch is explicitly out of scope: an
// allowed call with no registry entry checks its args and yields to
// the runtime gate (S5-exec parked), never to a provider.
//
// Positions are real lines and columns resolved through
// prog.Source (the shared lexer.LineTable): offsets and spans stay
// byte-exact on multi-line programs, and line/column name the true
// line and the byte column from its start.
//
// Only the standard library is used.
package checker

import (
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
)

// lenBuiltin and printBuiltin are the two language builtins (never
// registry entries): their arity of 1 is pinned here, their operand
// types stay runtime-owned. Calls through these names never consult
// Sigs, even if the host registers one under the same name.
const (
	lenBuiltin   = "len"
	printBuiltin = "print"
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

// Host is the single per-execution host description (no globals):
// Allow gates callees (nil opens all) and Sigs carries the static
// signatures keyed by callee name. A callee with no entry is not
// statically arity-checkable — it stays a runtime gate (allow
// decides), documented, never dispatched here.
type Host struct {
	Allow func(name string) bool
	Sigs  map[string]Sig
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
	if prog == nil {
		return nil
	}
	scope := &scope{
		bound:    make(map[string]bool),
		declared: make(map[string]bool),
		host:     host,
		lines:    lines,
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

// scope tracks live for-bindings (bound) plus every for name declared
// so far (declared) to tell use-outside-body (out-of-scope) apart from
// never-bound (undefined-name). host is the per-execution registry;
// lines resolves every position through prog.Source.
type scope struct {
	bound    map[string]bool
	declared map[string]bool
	host     Host
	lines    lexer.LineTable
}

// spanPos resolves a byte span through the parsed source: the
// single shared projection every Check refusal uses.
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
	case *parser.DictLit:
		// T11 passthrough (S3): keys are string literals needing no
		// binding; values share the enclosing scope in source order.
		for _, val := range node.Values {
			if err := s.checkExpr(val); err != nil {
				return err
			}
		}
		return nil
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
	defer delete(s.bound, name)
	return s.checkNode(stmt.Body)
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
		if len(call.Args) != 1 {
			return s.fail(RuleArityMismatch,
				fmt.Sprintf("arity mismatch %q: expects 1 argument, got %d", name, len(call.Args)),
				call.Span)
		}
	} else if sig, ok := s.host.Sigs[name]; ok {
		if len(call.Args) < sig.minArgs() || len(call.Args) > sig.maxArgs() {
			return s.fail(RuleArityMismatch,
				fmt.Sprintf("arity mismatch %q: expects %s, got %d", name, sig.expectation(), len(call.Args)),
				call.Span)
		}
	}
	for _, arg := range call.Args {
		if err := s.checkExpr(arg); err != nil {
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
		// For-bound idents are always ints (for x in N ranges
		// 0..n-1). Anything else is unbound — the args walk
		// reports it, so there is no known type to return here.
		if s.bound[node.Name] {
			return ValInt, true
		}
		return "", false
	case *parser.CallExpr:
		// Allowed calls yield nil by contract (S5-exec parked);
		// len is the builtin exception with its known int return.
		if node.Func.Name == lenBuiltin {
			return ValInt, true
		}
		return ValNil, true
	default:
		return "", false
	}
}

func (s *scope) checkIdent(ident *parser.Ident) error {
	if s.bound[ident.Name] {
		return nil
	}
	if s.declared[ident.Name] {
		return s.fail(RuleOutOfScope,
			fmt.Sprintf("out of scope %q", ident.Name),
			ident.Span)
	}
	return s.fail(RuleUndefinedName,
		fmt.Sprintf("undefined name %q", ident.Name),
		ident.Span)
}
