// Package parser is the first production caller of the T1/T2 lexer
// token stream (lexer.Scan resolves through Parse), closing the T1
// orphan seam: the lexer no longer has zero in-repo callers.
//
// T3 covers structure only (S2/S3): recursive-descent parsing of
// blocks, if/else (else optional, else-if chains), call expressions,
// identifiers, and int/string/bool/nil literals over the exact lexer
// surface. There is no evaluation and no type or arity checking —
// that is T5. T4 adds the single iteration form `for x in xs { }`
// (S2): it parses ONLY in Block bodies, where x must be a plain
// Ident, `in` is a contextual Ident match, xs is any Expr, and the
// body is a Block. A Program-level `for` is a positioned rejection
// naming the top-level rule, and any Reserved token in
// statement/expression position is a positioned rejection naming the
// word and the rule; `in` stays an ordinary Ident elsewhere.
// Binary and unary operators keep their shape in the
// tree (BinaryExpr/UnaryExpr) with Go-like precedence; assignment,
// field access, and indexing are not T3 grammar and fail positioned.
//
// Every AST node carries its byte span (lexer.Span, End exclusive).
// Parse failures are a typed *Error carrying lexer.Pos/Span:
// unexpected tokens abort at the token, truncated input aborts at
// EOF — both with line/column positions (S3).
//
// Only the standard library is used.
package parser

import (
	"fmt"

	"github.com/Seinra/ariadne/internal/lexer"
)

// Node is any AST node; every node reports its byte span.
type Node interface {
	NodeSpan() lexer.Span
}

// Stmt is a statement: IfStmt, Block, or any expression used in
// statement position (calls, identifiers, literals, operators).
type Stmt interface {
	Node
	stmtNode()
}

// Expr is an expression: it may also stand alone as a statement.
type Expr interface {
	Stmt
	exprNode()
}

// Program is a translation unit: a statement sequence plus EOF.
// Source retains the exact text Parse scanned: downstream passes
// (checker.Check, runtime.Run) resolve every position against
// this text, never another string.
type Program struct {
	Stmts []Stmt
	Span  lexer.Span
	// Source is the text Parse scanned. Check and Run resolve
	// positions through it; ParseTokens records the src it was
	// given. A hand-built Program with no Source resolves every
	// position to line 1 (offsets and spans stay exact).
	Source string
}

// NodeSpan reports the source span of the program.
func (p *Program) NodeSpan() lexer.Span { return p.Span }

// Block is a brace-delimited statement sequence.
type Block struct {
	Stmts []Stmt
	Span  lexer.Span
}

func (b *Block) stmtNode()            {}
func (b *Block) NodeSpan() lexer.Span { return b.Span }

// IfStmt is `if cond then [else]`. Else is nil when absent, a *Block
// for a plain else, or a *IfStmt for an else-if chain.
type IfStmt struct {
	Cond Expr
	Then *Block
	Else Stmt
	Span lexer.Span
}

func (s *IfStmt) stmtNode()            {}
func (s *IfStmt) NodeSpan() lexer.Span { return s.Span }

// ForStmt is `for x in xs body` (T4, S2): Var is the plain-Ident
// binding, Iter is any Expr, Body is the Block. It parses ONLY in
// Block bodies; a Program-level `for` is a positioned rejection.
type ForStmt struct {
	Var  *Ident
	Iter Expr
	Body *Block
	Span lexer.Span
}

func (s *ForStmt) stmtNode()            {}
func (s *ForStmt) NodeSpan() lexer.Span { return s.Span }

// AssignStmt is `name = value` (T17, S2): declaration and assignment
// in one step — `=` creates the binding and reassigns it, so there is
// no `redefined-name` refusal. Target is always a plain Ident;
// `a[0] = v` stays a positioned parse error (values are immutable).
type AssignStmt struct {
	Target *Ident
	Value  Expr
	Span   lexer.Span
}

func (s *AssignStmt) stmtNode()            {}
func (s *AssignStmt) NodeSpan() lexer.Span { return s.Span }

// Param is one `def` parameter (T17, S2): a plain Ident with an
// optional default expression. Defaults evaluate once, at definition
// time, in the defining scope; a required parameter after a defaulted
// one is a positioned parse error (rule: def). No `*args`/`**kwargs`
// — the surface stays positional-plus-keyword.
type Param struct {
	Name    *Ident
	Default Expr
	Span    lexer.Span
}

// DefStmt is `def name(params) [:] { body }` (T17, S2): the Starlark
// shape with Go braces — the optional colon tolerates Starlark
// readers, the Block stays the single body form (F6 intacto). The
// body value (last statement, nil when empty) is the return; there
// is no `return` keyword. The name binds in the current scope before
// the body checks, so recursion resolves.
type DefStmt struct {
	Name   *Ident
	Params []*Param
	Body   *Block
	Span   lexer.Span
}

func (s *DefStmt) stmtNode()            {}
func (s *DefStmt) NodeSpan() lexer.Span { return s.Span }

// KwArg is one `name = value` call argument (T17, S2): keyword
// arguments match `def` parameters by name, in any order, after all
// positionals. A positional after a keyword is a positioned parse
// error; duplicates and unknown names refuse in prevuelo.
type KwArg struct {
	Name  *Ident
	Value Expr
	Span  lexer.Span
}

// CallExpr is `name(args)`; the callee must be an identifier in T3.
type CallExpr struct {
	Func *Ident
	Args []Expr
	// Kwargs holds `name = value` arguments in source order (T17):
	// empty for the historical positional-only shape.
	Kwargs []*KwArg
	Span   lexer.Span
}

func (c *CallExpr) stmtNode()            {}
func (c *CallExpr) exprNode()            {}
func (c *CallExpr) NodeSpan() lexer.Span { return c.Span }

// Ident is a variable or function name.
type Ident struct {
	Name string
	Span lexer.Span
}

func (i *Ident) stmtNode()            {}
func (i *Ident) exprNode()            {}
func (i *Ident) NodeSpan() lexer.Span { return i.Span }

// IntLit is a decimal integer literal in raw source text.
type IntLit struct {
	Value string
	Span  lexer.Span
}

func (l *IntLit) stmtNode()            {}
func (l *IntLit) exprNode()            {}
func (l *IntLit) NodeSpan() lexer.Span { return l.Span }

// StringLit is a double-quoted literal in raw source text
// (quotes included; unescaping is evaluation, out of scope).
type StringLit struct {
	Value string
	Span  lexer.Span
}

func (l *StringLit) stmtNode()            {}
func (l *StringLit) exprNode()            {}
func (l *StringLit) NodeSpan() lexer.Span { return l.Span }

// BoolLit is a true/false atom. Val is decoded (unlike IntLit/StringLit
// Value, which keep raw source text) — checkers match on Val directly,
// no unquoting or conversion required.
type BoolLit struct {
	Val  bool
	Span lexer.Span
}

func (l *BoolLit) stmtNode()            {}
func (l *BoolLit) exprNode()            {}
func (l *BoolLit) NodeSpan() lexer.Span { return l.Span }

// NilLit is the nil atom.
type NilLit struct {
	Span lexer.Span
}

func (l *NilLit) stmtNode()            {}
func (l *NilLit) exprNode()            {}
func (l *NilLit) NodeSpan() lexer.Span { return l.Span }

// ListLit is a list literal `[a, b]` (T11, S2): Elems evaluate
// left to right; `[]` is the empty list. Trailing comma is
// intentional (Go-like): `[x,]` parses exactly like `[x]`.
type ListLit struct {
	Elems []Expr
	Span  lexer.Span
}

func (l *ListLit) stmtNode()            {}
func (l *ListLit) exprNode()            {}
func (l *ListLit) NodeSpan() lexer.Span { return l.Span }

// DictLit is a dict literal `{"k": v}` (T11, S2): keys are
// string literals only (Astrin str-keys precedent), values are any
// Expr evaluated in source order (last duplicate key wins). `{}` in
// expression position is the empty dict; `{}` in statement position
// stays an empty Block (T1-T10 compat) — see parseStatement.
type DictLit struct {
	Keys   []*StringLit
	Values []Expr
	Span   lexer.Span
}

func (d *DictLit) stmtNode()            {}
func (d *DictLit) exprNode()            {}
func (d *DictLit) NodeSpan() lexer.Span { return d.Span }

// CompClause is one `for x in iter` step of a comprehension (T17,
// S2), with an optional `if cond` filter. Clauses run left to right:
// each `for` may see every earlier binding, each `if` sees its own
// and every earlier `for`. Bindings never leak past the comprehension.
type CompClause struct {
	Var  *Ident
	Iter Expr
	If   Expr
	Span lexer.Span
}

// ListComp is `[elem for ... if ...]` (T17, S2): Elem evaluates once
// per passing binding tuple, left to right; `[]` stays the empty
// list, `[x,]` stays the trailing-comma literal — only `for` after
// the first element switches to comprehension shape.
type ListComp struct {
	Elem    Expr
	Clauses []*CompClause
	Span    lexer.Span
}

func (l *ListComp) stmtNode()            {}
func (l *ListComp) exprNode()            {}
func (l *ListComp) NodeSpan() lexer.Span { return l.Span }

// DictComp is `{key: value for ... if ...}` (T17, S2): keys may be
// any expression but must evaluate to strings (dicts are str-keyed);
// duplicate keys keep the last value in source order.
type DictComp struct {
	Key     Expr
	Value   Expr
	Clauses []*CompClause
	Span    lexer.Span
}

func (d *DictComp) stmtNode()            {}
func (d *DictComp) exprNode()            {}
func (d *DictComp) NodeSpan() lexer.Span { return d.Span }

// IndexExpr is `base[index]` (T11, S2): strings/lists index by int
// (byte offset for strings, negative rejected — no Python
// semantics), dicts by string (missing key rejected), anything else
// rejected. Chains left to right: `a[0][1]`, `f(x)[0]`.
type IndexExpr struct {
	Base  Expr
	Index Expr
	Span  lexer.Span
}

func (e *IndexExpr) stmtNode()            {}
func (e *IndexExpr) exprNode()            {}
func (e *IndexExpr) NodeSpan() lexer.Span { return e.Span }

// BinaryExpr is `left op right` for the T3 operator set
// (||, &&, ==, !=, <, <=, >, >=, +, -, *, /, %).
type BinaryExpr struct {
	Op    lexer.Kind
	Left  Expr
	Right Expr
	Span  lexer.Span
}

func (e *BinaryExpr) stmtNode()            {}
func (e *BinaryExpr) exprNode()            {}
func (e *BinaryExpr) NodeSpan() lexer.Span { return e.Span }

// UnaryExpr is `op operand` for prefix `!` and `-`.
type UnaryExpr struct {
	Op      lexer.Kind
	Operand Expr
	Span    lexer.Span
}

func (e *UnaryExpr) stmtNode()            {}
func (e *UnaryExpr) exprNode()            {}
func (e *UnaryExpr) NodeSpan() lexer.Span { return e.Span }

// Error is a positioned parse failure (S3).
type Error struct {
	Msg  string
	Pos  lexer.Pos
	Span lexer.Span
}

// Error implements error.
func (e *Error) Error() string {
	return fmt.Sprintf("parser: %s at line %d column %d (offset %d)",
		e.Msg, e.Pos.Line, e.Pos.Column, e.Pos.Offset)
}

// binaryPrec ranks the T3 binary operators, lowest number binds loosest.
// parseBinary recurses with prec+1, which keeps same-rank operators
// left-associative; unary -/! bind tighter than every entry here.
// Rank meanings: 1 disjunction, 2 conjunction, 3 equality,
// 4 comparison, 5 additive, 6 multiplicative.
var binaryPrec = map[lexer.Kind]int{
	lexer.Or:      1,
	lexer.And:     2,
	lexer.Eq:      3,
	lexer.NotEq:   3,
	lexer.Lt:      4,
	lexer.Le:      4,
	lexer.Gt:      4,
	lexer.Ge:      4,
	lexer.Plus:    5,
	lexer.Minus:   5,
	lexer.Star:    6,
	lexer.Slash:   6,
	lexer.Percent: 6,
}

// Parse scans src with the T1/T2 lexer and parses the token stream.
func Parse(src string) (*Program, error) {
	tokens, err := lexer.Scan(src)
	if err != nil {
		return nil, err
	}
	return ParseTokens(tokens, src)
}

// ParseTokens parses an already-scanned token stream; src backs the
// line/column accounting of parse errors and is retained as
// Program.Source.
func ParseTokens(tokens []lexer.Token, src string) (*Program, error) {
	p := &parser{tokens: tokens, src: src, lines: lexer.NewLineTable(src)}
	return p.parseProgram()
}

// parser is a cursor over one token stream. lines is the shared
// lexer.LineTable over src: every failure resolves through it.
type parser struct {
	tokens []lexer.Token
	next   int
	src    string
	lines  lexer.LineTable
}

func (p *parser) peek() lexer.Token {
	if p.next < len(p.tokens) {
		return p.tokens[p.next]
	}
	off := len(p.src)
	return lexer.Token{Kind: lexer.EOF, Span: lexer.Span{Start: off, End: off}}
}

func (p *parser) advance() lexer.Token {
	tok := p.peek()
	if p.next < len(p.tokens) {
		p.next++
	}
	return tok
}

func (p *parser) failAt(tok lexer.Token, msg string) *Error {
	return &Error{Msg: msg, Pos: p.lines.Resolve(tok.Span.Start), Span: tok.Span}
}

// describe renders a token for diagnostics. Reserved tokens render
// with their word so rejections name the word and the rule.
func describe(tok lexer.Token) string {
	switch tok.Kind {
	case lexer.EOF:
		return "end of input"
	case lexer.Reserved:
		return fmt.Sprintf("reserved word %q", tok.Lit)
	case lexer.Ident, lexer.Int, lexer.String:
		return fmt.Sprintf("%s(%q)", tok.Kind, tok.Lit)
	default:
		return fmt.Sprintf("%q", tok.Kind.String())
	}
}

func (p *parser) parseProgram() (*Program, error) {
	var stmts []Stmt
	for {
		tok := p.peek()
		if tok.Kind == lexer.EOF {
			break
		}
		if tok.Kind == lexer.Semicolon {
			p.advance()
			continue
		}
		if tok.Kind == lexer.For {
			return nil, p.failAt(tok, "for statement not allowed at top level (rule: Program; for only in Block bodies)")
		}
		stmt, err := p.parseStatement()
		if err != nil {
			return nil, err
		}
		stmts = append(stmts, stmt)
	}
	return &Program{Stmts: stmts, Span: lexer.Span{Start: 0, End: len(p.src)}, Source: p.src}, nil
}

func (p *parser) parseStatement() (Stmt, error) {
	if p.peek().Kind == lexer.Reserved {
		tok := p.peek()
		return nil, p.failAt(tok, fmt.Sprintf("reserved word %q not allowed here (rule: statement)", tok.Lit))
	}
	switch p.peek().Kind {
	case lexer.If:
		return p.parseIf()
	case lexer.For:
		return p.parseFor()
	case lexer.Def:
		return p.parseDef()
	case lexer.LBrace:
		// `{` starts a Block — unless it opens a dict literal
		// (T11): LBrace String Colon (or any key-token Colon, so
		// non-string keys fail inside parseDictLit with the dict
		// rule instead of a stray Block error). `{}` stays a Block
		// (T1-T10 compat); `{}` as a value parses via parsePrimary
		// in expression positions (call args, list elems, ...).
		if p.isDictAhead() {
			return p.parseExpr()
		}
		return p.parseBlock()
	default:
		// T17: `name = value` declares and assigns. The lookahead
		// needs no disambiguation beyond Ident+Assign: `==` lexes
		// as Eq, and `a[0] = v` still parses `a[0]` as the
		// expression, failing positioned on the stray `=`.
		if p.peek().Kind == lexer.Ident && p.lookahead(1) == lexer.Assign {
			return p.parseAssign()
		}
		return p.parseExpr()
	}
}

// lookahead reports the Kind `off` tokens past the cursor (off 0 is
// the peek). Past-the-end reads EOF so assign/dict probes stay total.
func (p *parser) lookahead(off int) lexer.Kind {
	if p.next+off < len(p.tokens) {
		return p.tokens[p.next+off].Kind
	}
	return lexer.EOF
}

// parseAssign parses `name = value` given the Ident+Assign lookahead
// (T17): the target is the already-peeked Ident, the value is a full
// Expr, and the span covers both. No `:=`, no redefined-name rule.
func (p *parser) parseAssign() (Stmt, error) {
	target := p.advance()
	p.advance()
	value, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	return &AssignStmt{
		Target: &Ident{Name: target.Lit, Span: target.Span},
		Value:  value,
		Span:   lexer.Span{Start: target.Span.Start, End: value.NodeSpan().End},
	}, nil
}

// parseDef parses `def name(params) [:] { body }` (T17): the name
// is a plain Ident, each parameter is `name` or `name = default`,
// and the body is a Block. A required parameter after a defaulted
// one fails positioned (rule: def); so does a reserved word anywhere
// in the header. The colon between `)` and `{` is optional —
// Starlark familiarity without a second body form.
func (p *parser) parseDef() (*DefStmt, error) {
	head := p.advance()
	nameTok := p.peek()
	if nameTok.Kind == lexer.Reserved {
		return nil, p.failAt(nameTok, fmt.Sprintf("reserved word %q not allowed as function name (rule: def)", nameTok.Lit))
	}
	if nameTok.Kind != lexer.Ident {
		return nil, p.failAt(nameTok, fmt.Sprintf(`expected function name after "def", got %s (rule: def)`, describe(nameTok)))
	}
	name := p.advance()
	if p.peek().Kind != lexer.LParen {
		return nil, p.failAt(p.peek(), fmt.Sprintf(`expected "(" after function name, got %s (rule: def)`, describe(p.peek())))
	}
	p.advance()
	var params []*Param
	seenDefault := false
	seen := make(map[string]bool)
	for {
		if p.peek().Kind == lexer.RParen {
			p.advance()
			break
		}
		paramTok := p.peek()
		if paramTok.Kind == lexer.Reserved {
			return nil, p.failAt(paramTok, fmt.Sprintf("reserved word %q not allowed as parameter name (rule: def)", paramTok.Lit))
		}
		if paramTok.Kind != lexer.Ident {
			return nil, p.failAt(paramTok, fmt.Sprintf(`expected parameter name, got %s (rule: def)`, describe(paramTok)))
		}
		paramName := p.advance()
		if seen[paramName.Lit] {
			return nil, p.failAt(paramTok, fmt.Sprintf("duplicate parameter %q (rule: def)", paramName.Lit))
		}
		seen[paramName.Lit] = true
		param := &Param{Name: &Ident{Name: paramName.Lit, Span: paramName.Span}, Span: paramName.Span}
		if p.peek().Kind == lexer.Assign {
			p.advance()
			def, err := p.parseExpr()
			if err != nil {
				return nil, err
			}
			param.Default = def
			param.Span.End = def.NodeSpan().End
			seenDefault = true
		} else if seenDefault {
			return nil, p.failAt(paramTok, fmt.Sprintf("required parameter %q follows a defaulted one (rule: def)", paramName.Lit))
		}
		params = append(params, param)
		switch next := p.peek(); next.Kind {
		case lexer.Comma:
			p.advance()
			if p.peek().Kind == lexer.RParen {
				p.advance()
				goto done
			}
		case lexer.RParen:
			// Consumed at the top of the next iteration.
		default:
			return nil, p.failAt(next, fmt.Sprintf("expected %q or %q, got %s (rule: def)", ",", ")", describe(next)))
		}
	}
done:
	if p.peek().Kind == lexer.Colon {
		p.advance()
	}
	if p.peek().Kind != lexer.LBrace {
		return nil, p.failAt(p.peek(), fmt.Sprintf(`expected "{" after def header, got %s (rule: def)`, describe(p.peek())))
	}
	body, err := p.parseBlock()
	if err != nil {
		return nil, err
	}
	return &DefStmt{
		Name:   &Ident{Name: name.Lit, Span: name.Span},
		Params: params,
		Body:   body,
		Span:   lexer.Span{Start: head.Span.Start, End: body.Span.End},
	}, nil
}

func (p *parser) parseBlock() (*Block, error) {
	open := p.advance()
	var stmts []Stmt
	for {
		tok := p.peek()
		switch tok.Kind {
		case lexer.RBrace:
			end := p.advance()
			return &Block{Stmts: stmts, Span: lexer.Span{Start: open.Span.Start, End: end.Span.End}}, nil
		case lexer.EOF:
			return nil, p.failAt(tok, `unexpected end of input (expected "}")`)
		case lexer.Semicolon:
			p.advance()
		default:
			stmt, err := p.parseStatement()
			if err != nil {
				return nil, err
			}
			stmts = append(stmts, stmt)
		}
	}
}

func (p *parser) parseFor() (*ForStmt, error) {
	head := p.advance()
	bindTok := p.peek()
	if bindTok.Kind == lexer.Reserved {
		return nil, p.failAt(bindTok, fmt.Sprintf("reserved word %q not allowed as for binding (rule: for)", bindTok.Lit))
	}
	if bindTok.Kind != lexer.Ident {
		return nil, p.failAt(bindTok, fmt.Sprintf(`expected identifier binding after "for", got %s (rule: for)`, describe(bindTok)))
	}
	binding := p.advance()
	v := &Ident{Name: binding.Lit, Span: binding.Span}
	inTok := p.peek()
	if inTok.Kind == lexer.Reserved {
		return nil, p.failAt(inTok, fmt.Sprintf("reserved word %q not allowed here, expected \"in\" after for binding (rule: for)", inTok.Lit))
	}
	if inTok.Kind != lexer.Ident || inTok.Lit != "in" {
		return nil, p.failAt(inTok, fmt.Sprintf(`expected "in" after for binding, got %s (rule: for)`, describe(inTok)))
	}
	p.advance()
	iter, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	if p.peek().Kind != lexer.LBrace {
		return nil, p.failAt(p.peek(), fmt.Sprintf(`expected "{" after for iterable, got %s (rule: for)`, describe(p.peek())))
	}
	body, err := p.parseBlock()
	if err != nil {
		return nil, err
	}
	return &ForStmt{Var: v, Iter: iter, Body: body, Span: lexer.Span{Start: head.Span.Start, End: body.Span.End}}, nil
}

func (p *parser) parseIf() (*IfStmt, error) {
	head := p.advance()
	cond, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	if p.peek().Kind != lexer.LBrace {
		return nil, p.failAt(p.peek(), fmt.Sprintf(`expected "{" after if condition, got %s`, describe(p.peek())))
	}
	thenBlock, err := p.parseBlock()
	if err != nil {
		return nil, err
	}
	end := thenBlock.Span.End
	var alt Stmt
	if p.peek().Kind == lexer.Else {
		p.advance()
		switch p.peek().Kind {
		case lexer.If:
			chain, err := p.parseIf()
			if err != nil {
				return nil, err
			}
			alt = chain
			end = chain.Span.End
		case lexer.LBrace:
			other, err := p.parseBlock()
			if err != nil {
				return nil, err
			}
			alt = other
			end = other.Span.End
		default:
			return nil, p.failAt(p.peek(), fmt.Sprintf(`expected "{" or "if" after else, got %s`, describe(p.peek())))
		}
	}
	return &IfStmt{Cond: cond, Then: thenBlock, Else: alt, Span: lexer.Span{Start: head.Span.Start, End: end}}, nil
}

func (p *parser) parseExpr() (Expr, error) {
	return p.parseBinary(1)
}

func (p *parser) parseBinary(minPrec int) (Expr, error) {
	left, err := p.parseUnary()
	if err != nil {
		return nil, err
	}
	for {
		prec, ok := binaryPrec[p.peek().Kind]
		if !ok || prec < minPrec {
			return left, nil
		}
		op := p.advance()
		right, err := p.parseBinary(prec + 1)
		if err != nil {
			return nil, err
		}
		left = &BinaryExpr{
			Op:    op.Kind,
			Left:  left,
			Right: right,
			Span:  lexer.Span{Start: left.NodeSpan().Start, End: right.NodeSpan().End},
		}
	}
}

func (p *parser) parseUnary() (Expr, error) {
	tok := p.peek()
	if tok.Kind == lexer.Not || tok.Kind == lexer.Minus {
		p.advance()
		operand, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		return &UnaryExpr{
			Op:      tok.Kind,
			Operand: operand,
			Span:    lexer.Span{Start: tok.Span.Start, End: operand.NodeSpan().End},
		}, nil
	}
	return p.parsePostfix()
}

// colonAt reports whether the token `offset` positions past the cursor
// is a Colon. Both dict-lookahead helpers share this single test —
// the words around it differ by call site, the Colon rule does not.
func (p *parser) colonAt(offset int) bool {
	if p.next+offset >= len(p.tokens) {
		return false
	}
	return p.tokens[p.next+offset].Kind == lexer.Colon
}

func (p *parser) isDictAhead() bool {
	// Caller peeks LBrace at p.next. Dict iff token after `{` plus
	// Colon: `{ "k" :` (and non-string `{1 :` for the dict-rule
	// error). Needs two lookahead tokens; anything shorter is a Block.
	if p.next+2 >= len(p.tokens) {
		return false
	}
	if p.tokens[p.next+1].Kind == lexer.RBrace {
		return false
	}
	return p.colonAt(2)
}

// isDictRestAhead reports whether the already-consumed `{` (tok in
// parsePrimary) opens a dict literal: the key at the cursor plus a
// Colon next. `{}` never reaches here (handled by the RBrace peek).
func (p *parser) isDictRestAhead() bool {
	return p.colonAt(1)
}

func (p *parser) parsePostfix() (Expr, error) {
	base, err := p.parsePrimary()
	if err != nil {
		return nil, err
	}
	// Calls and indexes chain left to right (T11): `f(x)[0]`,
	// `a[0][1]`. A call still needs a plain Ident callee —
	// `a[0](1)` fails closed like T3.
	for {
		switch p.peek().Kind {
		case lexer.LParen:
			ident, ok := base.(*Ident)
			if !ok {
				return nil, p.failAt(p.peek(), `unexpected token "(" (callee must be an identifier)`)
			}
			base, err = p.parseCallArgs(ident)
			if err != nil {
				return nil, err
			}
		case lexer.LBracket:
			p.advance()
			index, err := p.parseExpr()
			if err != nil {
				return nil, err
			}
			if p.peek().Kind != lexer.RBracket {
				return nil, p.failAt(p.peek(), fmt.Sprintf("expected %q, got %s", "]", describe(p.peek())))
			}
			end := p.advance()
			base = &IndexExpr{
				Base:  base,
				Index: index,
				Span:  lexer.Span{Start: base.NodeSpan().Start, End: end.Span.End},
			}
		default:
			return base, nil
		}
	}
}

// parseCallArgs parses `(args)` after the callee name. A trailing comma
// is intentional (Go-like): `f(x,)` parses exactly like `f(x)` — one
// span formula, one return. T17: `name = value` arguments are keyword
// arguments (source order in Kwargs); positionals after a keyword fail
// positioned, since matching runs left to right.
func (p *parser) parseCallArgs(fn *Ident) (Expr, error) {
	p.advance()
	var args []Expr
	var kwargs []*KwArg
	var end lexer.Token
	for {
		if p.peek().Kind == lexer.RParen {
			end = p.advance()
			break
		}
		if p.peek().Kind == lexer.Ident && p.lookahead(1) == lexer.Assign {
			name := p.advance()
			p.advance()
			value, err := p.parseExpr()
			if err != nil {
				return nil, err
			}
			kwargs = append(kwargs, &KwArg{
				Name:  &Ident{Name: name.Lit, Span: name.Span},
				Value: value,
				Span:  lexer.Span{Start: name.Span.Start, End: value.NodeSpan().End},
			})
		} else {
			if len(kwargs) > 0 {
				return nil, p.failAt(p.peek(), fmt.Sprintf(`positional argument follows keyword argument (rule: call)`))
			}
			arg, err := p.parseExpr()
			if err != nil {
				return nil, err
			}
			args = append(args, arg)
		}
		switch next := p.peek(); next.Kind {
		case lexer.Comma:
			p.advance()
		case lexer.RParen:
			// Consumed at the top of the next iteration.
		default:
			return nil, p.failAt(next, fmt.Sprintf("expected %q or %q, got %s", ",", ")", describe(next)))
		}
	}
	return &CallExpr{Func: fn, Args: args, Kwargs: kwargs, Span: lexer.Span{Start: fn.Span.Start, End: end.Span.End}}, nil
}

// parseListLit parses `[elems]` given the already-consumed `[` open
// (T11). Elements are full Expr in source order; `[]` is empty; a
// trailing comma is intentional (Go-like): `[x,]` parses exactly
// like `[x]`. T17: `for` after the first element switches to
// comprehension shape — `[elem for x in xs if cond]` with one or
// more for-clauses, each optionally filtered.
func (p *parser) parseListLit(open lexer.Token) (Expr, error) {
	if p.peek().Kind == lexer.RBracket {
		end := p.advance()
		return &ListLit{Span: lexer.Span{Start: open.Span.Start, End: end.Span.End}}, nil
	}
	first, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	if p.peek().Kind == lexer.For {
		clauses, end, err := p.parseCompClauses()
		if err != nil {
			return nil, err
		}
		if p.peek().Kind != lexer.RBracket {
			return nil, p.failAt(p.peek(), fmt.Sprintf("expected %q after comprehension, got %s", "]", describe(p.peek())))
		}
		close := p.advance()
		_ = end
		return &ListComp{Elem: first, Clauses: clauses, Span: lexer.Span{Start: open.Span.Start, End: close.Span.End}}, nil
	}
	elems := []Expr{first}
	for {
		switch next := p.peek(); next.Kind {
		case lexer.Comma:
			p.advance()
			if p.peek().Kind == lexer.RBracket {
				end := p.advance()
				return &ListLit{Elems: elems, Span: lexer.Span{Start: open.Span.Start, End: end.Span.End}}, nil
			}
			elem, err := p.parseExpr()
			if err != nil {
				return nil, err
			}
			elems = append(elems, elem)
		case lexer.RBracket:
			end := p.advance()
			return &ListLit{Elems: elems, Span: lexer.Span{Start: open.Span.Start, End: end.Span.End}}, nil
		default:
			return nil, p.failAt(next, fmt.Sprintf("expected %q or %q, got %s", ",", "]", describe(next)))
		}
	}
}

// parseCompClauses parses one or more `for x in iter [if cond]`
// steps (T17): each `for` binds a plain Ident, `in` stays the
// contextual Ident match, the iterable is any Expr, and the optional
// `if` filter is any Expr. The caller guarantees the peek is `for`.
// It returns the clauses plus the end offset of the last clause.
func (p *parser) parseCompClauses() ([]*CompClause, lexer.Span, error) {
	var clauses []*CompClause
	var end lexer.Span
	for p.peek().Kind == lexer.For {
		head := p.advance()
		bindTok := p.peek()
		if bindTok.Kind == lexer.Reserved {
			return nil, end, p.failAt(bindTok, fmt.Sprintf("reserved word %q not allowed as comprehension binding (rule: comprehension)", bindTok.Lit))
		}
		if bindTok.Kind != lexer.Ident {
			return nil, end, p.failAt(bindTok, fmt.Sprintf(`expected identifier binding after "for", got %s (rule: comprehension)`, describe(bindTok)))
		}
		binding := p.advance()
		inTok := p.peek()
		if inTok.Kind == lexer.Reserved {
			return nil, end, p.failAt(inTok, fmt.Sprintf("reserved word %q not allowed here, expected \"in\" after comprehension binding (rule: comprehension)", inTok.Lit))
		}
		if inTok.Kind != lexer.Ident || inTok.Lit != "in" {
			return nil, end, p.failAt(inTok, fmt.Sprintf(`expected "in" after comprehension binding, got %s (rule: comprehension)`, describe(inTok)))
		}
		p.advance()
		iter, err := p.parseExpr()
		if err != nil {
			return nil, end, err
		}
		clause := &CompClause{
			Var:  &Ident{Name: binding.Lit, Span: binding.Span},
			Iter: iter,
			Span: lexer.Span{Start: head.Span.Start, End: iter.NodeSpan().End},
		}
		if p.peek().Kind == lexer.If {
			p.advance()
			cond, err := p.parseExpr()
			if err != nil {
				return nil, end, err
			}
			clause.If = cond
			clause.Span.End = cond.NodeSpan().End
		}
		end = clause.Span
		clauses = append(clauses, clause)
	}
	return clauses, end, nil
}

// parseDictLit parses `{"k": v}` given the already-consumed `{`
// open (T11). Literal keys must be string literals (rule: dict);
// values are full Expr in source order. `{}` is the empty dict; a
// trailing comma is intentional: `{"a": 1,}` parses like `{"a": 1}`.
// T17: a non-literal key opens the comprehension shape instead —
// `{key: value for x in xs if cond}` — and `for` after a literal
// pair does the same. Non-literal keys without `for` keep the
// positioned dict-rule error, so `{1: 2}` still fails where it did.
func (p *parser) parseDictLit(open lexer.Token) (Expr, error) {
	if p.peek().Kind == lexer.RBrace {
		end := p.advance()
		return &DictLit{Span: lexer.Span{Start: open.Span.Start, End: end.Span.End}}, nil
	}
	keyTok := p.peek()
	if keyTok.Kind == lexer.Reserved {
		return nil, p.failAt(keyTok, fmt.Sprintf("reserved word %q not allowed here, dict keys must be string literals (rule: dict)", keyTok.Lit))
	}
	var compKey Expr
	var keys []*StringLit
	if keyTok.Kind == lexer.String {
		key := p.advance()
		keys = []*StringLit{{Value: key.Lit, Span: key.Span}}
	} else {
		key, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		compKey = key
	}
	if p.peek().Kind != lexer.Colon {
		if compKey != nil {
			return nil, p.failAt(p.peek(), fmt.Sprintf("expected %q after dict key, got %s (rule: dict)", ":", describe(p.peek())))
		}
		return nil, p.failAt(p.peek(), fmt.Sprintf("expected %q after dict key, got %s (rule: dict)", ":", describe(p.peek())))
	}
	p.advance()
	firstVal, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	if p.peek().Kind == lexer.For {
		if compKey == nil {
			compKey = keys[0]
		}
		clauses, _, err := p.parseCompClauses()
		if err != nil {
			return nil, err
		}
		if p.peek().Kind != lexer.RBrace {
			return nil, p.failAt(p.peek(), fmt.Sprintf("expected %q after comprehension, got %s", "}", describe(p.peek())))
		}
		end := p.advance()
		return &DictComp{Key: compKey, Value: firstVal, Clauses: clauses, Span: lexer.Span{Start: open.Span.Start, End: end.Span.End}}, nil
	}
	if compKey != nil {
		return nil, p.failAt(keyTok, fmt.Sprintf("dict keys must be string literals, got %s (rule: dict)", describe(keyTok)))
	}
	values := []Expr{firstVal}
	for {
		switch next := p.peek(); next.Kind {
		case lexer.Comma:
			p.advance()
			if p.peek().Kind == lexer.RBrace {
				end := p.advance()
				return &DictLit{Keys: keys, Values: values, Span: lexer.Span{Start: open.Span.Start, End: end.Span.End}}, nil
			}
			keyTok := p.peek()
			if keyTok.Kind == lexer.Reserved {
				return nil, p.failAt(keyTok, fmt.Sprintf("reserved word %q not allowed here, dict keys must be string literals (rule: dict)", keyTok.Lit))
			}
			if keyTok.Kind != lexer.String {
				return nil, p.failAt(keyTok, fmt.Sprintf("dict keys must be string literals, got %s (rule: dict)", describe(keyTok)))
			}
			key := p.advance()
			keys = append(keys, &StringLit{Value: key.Lit, Span: key.Span})
			if p.peek().Kind != lexer.Colon {
				return nil, p.failAt(p.peek(), fmt.Sprintf("expected %q after dict key, got %s (rule: dict)", ":", describe(p.peek())))
			}
			p.advance()
			val, err := p.parseExpr()
			if err != nil {
				return nil, err
			}
			values = append(values, val)
		case lexer.RBrace:
			end := p.advance()
			return &DictLit{Keys: keys, Values: values, Span: lexer.Span{Start: open.Span.Start, End: end.Span.End}}, nil
		default:
			return nil, p.failAt(next, fmt.Sprintf("expected %q or %q, got %s (rule: dict)", ",", "}", describe(next)))
		}
	}
}

func (p *parser) parsePrimary() (Expr, error) {
	tok := p.advance()
	if tok.Kind == lexer.Reserved {
		return nil, p.failAt(tok, fmt.Sprintf("reserved word %q not allowed here (rule: expression)", tok.Lit))
	}
	switch tok.Kind {
	case lexer.Ident:
		return &Ident{Name: tok.Lit, Span: tok.Span}, nil
	case lexer.Int:
		return &IntLit{Value: tok.Lit, Span: tok.Span}, nil
	case lexer.String:
		return &StringLit{Value: tok.Lit, Span: tok.Span}, nil
	case lexer.True:
		return &BoolLit{Val: true, Span: tok.Span}, nil
	case lexer.False:
		return &BoolLit{Val: false, Span: tok.Span}, nil
	case lexer.Nil:
		return &NilLit{Span: tok.Span}, nil
	case lexer.LBracket:
		return p.parseListLit(tok)
	case lexer.LBrace:
		// `{` in expression position (T11): `{}` is the empty dict
		// and `{k:` (Colon lookahead past the key) is a dict
		// literal; anything else keeps the T3 shape —
		// `expected expression, got "{"` at the brace — so
		// `if { y }` still reads as a missing condition.
		if p.peek().Kind == lexer.RBrace || p.isDictRestAhead() {
			return p.parseDictLit(tok)
		}
		return nil, p.failAt(tok, fmt.Sprintf("expected expression, got %s", describe(tok)))
	case lexer.LParen:
		// Parenthesized expressions unwrap: the returned node is the
		// inner expression, so its Span excludes the parens.
		inner, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		if p.peek().Kind != lexer.RParen {
			return nil, p.failAt(p.peek(), fmt.Sprintf("expected %q, got %s", ")", describe(p.peek())))
		}
		p.advance()
		return inner, nil
	default:
		return nil, p.failAt(tok, fmt.Sprintf("expected expression, got %s", describe(tok)))
	}
}
