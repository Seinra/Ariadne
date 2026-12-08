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
type Program struct {
	Stmts []Stmt
	Span  lexer.Span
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

// CallExpr is `name(args)`; the callee must be an identifier in T3.
type CallExpr struct {
	Func *Ident
	Args []Expr
	Span lexer.Span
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
// line/column accounting of parse errors.
func ParseTokens(tokens []lexer.Token, src string) (*Program, error) {
	p := &parser{tokens: tokens, src: src}
	return p.parseProgram()
}

// parser is a cursor over one token stream.
type parser struct {
	tokens []lexer.Token
	next   int
	src    string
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
	return &Error{Msg: msg, Pos: offsetPos(p.src, tok.Span.Start), Span: tok.Span}
}

// offsetPos maps a byte offset to a 1-based line/column with the same
// newline accounting as the lexer (CRLF collapses, lone CR is a break).
// Canonical rule lives in lexer.skipSpaceAndComments; parity is pinned
// by TestParserErrorAfterBlockCommentNewlines.
func offsetPos(src string, off int) lexer.Pos {
	if off > len(src) {
		off = len(src)
	}
	line, col := 1, 1
	idx := 0
	for idx < off {
		switch src[idx] {
		case '\r':
			if idx+1 < len(src) && src[idx+1] == '\n' {
				idx += 2
			} else {
				idx++
			}
			line++
			col = 1
		case '\n':
			idx++
			line++
			col = 1
		default:
			idx++
			col++
		}
	}
	return lexer.Pos{Offset: off, Line: line, Column: col}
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
	return &Program{Stmts: stmts, Span: lexer.Span{Start: 0, End: len(p.src)}}, nil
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
	case lexer.LBrace:
		return p.parseBlock()
	default:
		return p.parseExpr()
	}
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

func (p *parser) parsePostfix() (Expr, error) {
	primary, err := p.parsePrimary()
	if err != nil {
		return nil, err
	}
	if p.peek().Kind != lexer.LParen {
		return primary, nil
	}
	ident, ok := primary.(*Ident)
	if !ok {
		return nil, p.failAt(p.peek(), `unexpected token "(" (callee must be an identifier)`)
	}
	return p.parseCallArgs(ident)
}

// parseCallArgs parses `(args)` after the callee name. A trailing comma
// is intentional (Go-like): `f(x,)` parses exactly like `f(x)` — one
// span formula, one return.
func (p *parser) parseCallArgs(fn *Ident) (Expr, error) {
	p.advance()
	var args []Expr
	var end lexer.Token
	for {
		if p.peek().Kind == lexer.RParen {
			end = p.advance()
			break
		}
		arg, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		args = append(args, arg)
		switch next := p.peek(); next.Kind {
		case lexer.Comma:
			p.advance()
		case lexer.RParen:
			// Consumed at the top of the next iteration.
		default:
			return nil, p.failAt(next, fmt.Sprintf("expected %q or %q, got %s", ",", ")", describe(next)))
		}
	}
	return &CallExpr{Func: fn, Args: args, Span: lexer.Span{Start: fn.Span.Start, End: end.Span.End}}, nil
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
