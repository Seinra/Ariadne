// Package checker rejects unbound names before evaluation with typed
// rule errors: every rejection names its rule and carries the exact
// source span. It verifies three rules and nothing more.
//
// Check verifies three rules and nothing more: unbound Ident
// references (rule undefined-name), callees outside the allowlist hook
// (rule unbound-callable, naming the tool; a nil allow permits every
// callee — open by default, the host allowlist narrows it at
// integration), and for-iteration variables used outside their defining statement (rule out-of-scope).
// T11 nodes (ListLit, DictLit, IndexExpr) pass through with no new
// rules: elements/values/index walk in source order with the same
// scope, dict keys are string literals needing no binding; len/print
// arity stays runtime-owned (T5 gap L19, vigente).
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
// silently. Arity and type tables are explicitly out of scope: the
// language has no declarations or callable signatures yet).
//
// Positions are single-line projections (line 1, column offset+1):
// Check receives the parsed program without source text, so only the
// byte offset and span locate the fault exactly; offsets stay exact
// for multi-line programs while line/column project as single-line.
//
// Only the standard library is used.
package checker

import (
	"fmt"

	"github.com/Seinra/ariadne/internal/lexer"
	"github.com/Seinra/ariadne/internal/parser"
)

// Rule names carried by Error.Rule.
const (
	RuleUndefinedName   = "undefined-name"
	RuleUnboundCallable = "unbound-callable"
	RuleOutOfScope      = "out-of-scope"
	RuleUnsupportedNode = "unsupported-node"
)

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

// Check rejects unbound names in prog, returning nil when prog is
// clean. A nil allow permits every callee; a non-nil allow denies any
// callee name it reports false for. The first fault in source order
// wins. A nil program checks clean.
func Check(prog *parser.Program, allow func(name string) bool) error {
	if prog == nil {
		return nil
	}
	scope := &scope{
		bound:    make(map[string]bool),
		declared: make(map[string]bool),
		allow:    allow,
	}
	for _, stmt := range prog.Stmts {
		if err := scope.checkNode(stmt); err != nil {
			return err
		}
	}
	return nil
}

// scope tracks live for-bindings (bound) plus every for name declared
// so far (declared) to tell use-outside-body (out-of-scope) apart from
// never-bound (undefined-name).
type scope struct {
	bound    map[string]bool
	declared map[string]bool
	allow    func(name string) bool
}

// spanPos projects a byte span to its error position. Only the offset
// is exact without source text; line/column assume single-line input.
func spanPos(span lexer.Span) lexer.Pos {
	return lexer.Pos{Offset: span.Start, Line: 1, Column: span.Start + 1}
}

func (s *scope) fail(rule, msg string, span lexer.Span) *Error {
	return &Error{Rule: rule, Msg: msg, Pos: spanPos(span), Span: span}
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

// checkCall gates the callee through allow; the callee never consults
// variable scope. Args check in source order.
func (s *scope) checkCall(call *parser.CallExpr) error {
	if s.allow != nil && !s.allow(call.Func.Name) {
		return s.fail(RuleUnboundCallable,
			fmt.Sprintf("unbound callable %q", call.Func.Name),
			call.Func.Span)
	}
	for _, arg := range call.Args {
		if err := s.checkExpr(arg); err != nil {
			return err
		}
	}
	return nil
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
