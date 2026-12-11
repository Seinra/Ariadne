// Package lexer scans the Ariadne Go-minimal surface (S2) so the
// parser and checker can reject totally in pre-flight (S3).
//
// Surface pinned by T1+T2: keywords if/else/for/true/false/nil,
// identifiers, decimal-only int literals, double-quoted string literals with the
// escapes \\ \" \n \t \r, delimiters and operators
// ( ) { } [ ] , ; : . = == ! != + - * / % < <= > >= & && | || :=,
// line comments //... and block comments /* ... */ (skipped, spans
// retained via Comments), and byte-span tokens. Anything else
// ($ @ # \ ' ` ? ^ ~ non-ASCII, rune literals, unknown escapes,
// unterminated strings/comments) is a *Error carrying position.
//
// Spans are byte offsets into the source (End exclusive). Line and
// Column in Pos are 1-based; Column counts bytes from line start.
// Only the standard library is used.
package lexer

import (
	"fmt"
	"strings"
)

// Kind identifies a token class.
type Kind int

const (
	// EOF terminates every token stream with a zero-width span.
	EOF Kind = iota
	// Ident is [A-Za-z_][A-Za-z0-9_]* minus keywords.
	Ident
	// Int is [0-9]+ (raw text preserved).
	Int
	// String is a double-quoted literal including quotes.
	String
	// If, Else, For, True, False, Nil are the reserved keywords.
	If
	Else
	For
	True
	False
	Nil
	// Delimiters and operators.
	LParen
	RParen
	LBrace
	RBrace
	LBracket
	RBracket
	Comma
	Semicolon
	Colon
	Dot
	Assign
	Eq
	Not
	NotEq
	Plus
	Minus
	Star
	Slash
	Percent
	Lt
	Le
	Gt
	Ge
	Amp
	And
	Pipe
	Or
	Define
	// Def is the T17 function-definition keyword. `in` stays Ident.
	Def
	// Reserved is the single Kind for the T4 hostile surface
	// (func import package go defer chan load def lambda spawn race
	// cancel await yield class global nonlocal async). `in` stays Ident.
	Reserved
)

// String names the kind for diagnostics and tests.
func (k Kind) String() string {
	switch k {
	case EOF:
		return "EOF"
	case Ident:
		return "Ident"
	case Int:
		return "Int"
	case String:
		return "String"
	case If:
		return "if"
	case Else:
		return "else"
	case For:
		return "for"
	case True:
		return "true"
	case False:
		return "false"
	case Nil:
		return "nil"
	case LParen:
		return "("
	case RParen:
		return ")"
	case LBrace:
		return "{"
	case RBrace:
		return "}"
	case LBracket:
		return "["
	case RBracket:
		return "]"
	case Comma:
		return ","
	case Semicolon:
		return ";"
	case Colon:
		return ":"
	case Dot:
		return "."
	case Assign:
		return "="
	case Eq:
		return "=="
	case Not:
		return "!"
	case NotEq:
		return "!="
	case Plus:
		return "+"
	case Minus:
		return "-"
	case Star:
		return "*"
	case Slash:
		return "/"
	case Percent:
		return "%"
	case Lt:
		return "<"
	case Le:
		return "<="
	case Gt:
		return ">"
	case Ge:
		return ">="
	case Amp:
		return "&"
	case And:
		return "&&"
	case Pipe:
		return "|"
	case Or:
		return "||"
	case Define:
		return ":="
	case Def:
		return "def"
	case Reserved:
		return "reserved"
	default:
		return "unknown"
	}
}

// Pos is a 1-based line/column plus byte offset.
type Pos struct {
	Offset int
	Line   int
	Column int
}

// Span is a half-open byte range [Start, End).
type Span struct {
	Start int
	End   int
}

// Token is one scanned unit with its byte span.
type Token struct {
	Kind Kind
	Lit  string
	Span Span
}

// Comment is a skipped comment with its byte span.
type Comment struct {
	Text string
	Span Span
}

// Error is a lexer-level failure carrying position (S3).
type Error struct {
	Msg  string
	Pos  Pos
	Span Span
}

// Error implements error.
func (e *Error) Error() string {
	var b strings.Builder
	b.WriteString("lexer: ")
	b.WriteString(e.Msg)
	fmt.Fprintf(&b, " at line %d column %d (offset %d)", e.Pos.Line, e.Pos.Column, e.Pos.Offset)
	return b.String()
}

var keywords = map[string]Kind{
	"if":    If,
	"else":  Else,
	"for":   For,
	"true":  True,
	"false": False,
	"nil":   Nil,
	"def":   Def,
	// T4 hostile surface: one Reserved Kind for every word. `in`
	// stays an ordinary Ident (contextual match only in for headers).
	// T17: `def` left the surface for the Def keyword.
	"func":     Reserved,
	"import":   Reserved,
	"package":  Reserved,
	"go":       Reserved,
	"defer":    Reserved,
	"chan":     Reserved,
	"load":     Reserved,
	"lambda":   Reserved,
	"spawn":    Reserved,
	"race":     Reserved,
	"cancel":   Reserved,
	"await":    Reserved,
	"yield":    Reserved,
	"class":    Reserved,
	"global":   Reserved,
	"nonlocal": Reserved,
	"async":    Reserved,
}

// Lexer scans src incrementally.
type Lexer struct {
	src      string
	off      int
	line     int
	col      int
	comments []Comment
}

// New returns a Lexer over src.
func New(src string) *Lexer {
	return &Lexer{src: src, line: 1, col: 1}
}

// Comments returns skipped comments in scan order with spans.
func (l *Lexer) Comments() []Comment {
	out := make([]Comment, len(l.comments))
	copy(out, l.comments)
	return out
}

// Scan collects tokens through EOF (first error aborts).
func Scan(src string) ([]Token, error) {
	l := New(src)
	var toks []Token
	for {
		tok, err := l.Next()
		if err != nil {
			return nil, err
		}
		toks = append(toks, tok)
		if tok.Kind == EOF {
			return toks, nil
		}
	}
}

func (l *Lexer) pos() Pos {
	return Pos{Offset: l.off, Line: l.line, Column: l.col}
}

func (l *Lexer) failf(off int, pos Pos, format string, args ...any) *Error {
	return &Error{
		Msg:  fmt.Sprintf(format, args...),
		Pos:  pos,
		Span: Span{Start: off, End: l.off},
	}
}

// advance consumes one byte, tracking line/column.
// Caller handles '\r\n' collapsing before calling for '\r'.
func (l *Lexer) advance() byte {
	c := l.src[l.off]
	l.off++
	if c == '\n' {
		l.line++
		l.col = 1
	} else {
		l.col++
	}
	return c
}

func isLetter(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

func isWhitespace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

// skipSpaceAndComments consumes whitespace and comments, recording
// comment spans. It returns the first lexer error encountered
// (unterminated block comment).
func (l *Lexer) skipSpaceAndComments() error {
	for l.off < len(l.src) {
		c := l.src[l.off]
		if isWhitespace(c) {
			if c == '\r' && l.off+1 < len(l.src) && l.src[l.off+1] == '\n' {
				// Collapse CRLF: consume '\r' without line bump,
				// the '\n' below does the newline accounting.
				l.off++
				l.col++
				continue
			}
			if c == '\r' {
				// Lone CR acts as a newline.
				l.off++
				l.line++
				l.col = 1
				continue
			}
			l.advance()
			continue
		}
		if c == '/' && l.off+1 < len(l.src) && l.src[l.off+1] == '/' {
			start := l.off
			for l.off < len(l.src) && l.src[l.off] != '\n' && l.src[l.off] != '\r' {
				l.off++
				l.col++
			}
			l.comments = append(l.comments, Comment{Text: l.src[start:l.off], Span: Span{Start: start, End: l.off}})
			continue
		}
		if c == '/' && l.off+1 < len(l.src) && l.src[l.off+1] == '*' {
			if err := l.skipBlockComment(); err != nil {
				return err
			}
			continue
		}
		return nil
	}
	return nil
}

// skipBlockComment consumes one /* ... */ comment starting at l.off
// (which must point at '/'), recording its span. Line accounting
// mirrors skipSpaceAndComments: CRLF collapses, lone CR is a newline.
func (l *Lexer) skipBlockComment() error {
	start := l.off
	startPos := l.pos()
	l.off += 2
	l.col += 2
	closed := false
	for l.off < len(l.src) {
		if l.src[l.off] == '*' && l.off+1 < len(l.src) && l.src[l.off+1] == '/' {
			l.off += 2
			l.col += 2
			closed = true
			break
		}
		if l.src[l.off] == '\r' && l.off+1 < len(l.src) && l.src[l.off+1] == '\n' {
			l.off++
			l.col++
			continue
		}
		if l.src[l.off] == '\r' {
			// Lone CR acts as a newline (mirrors skipSpaceAndComments).
			l.off++
			l.line++
			l.col = 1
			continue
		}
		l.advance()
	}
	if !closed {
		return l.failf(start, startPos, "unterminated block comment")
	}
	l.comments = append(l.comments, Comment{Text: l.src[start:l.off], Span: Span{Start: start, End: l.off}})
	return nil
}

// scanString scans a quoted literal opened at start (which points at the
// opening quote): quote selects the style ('"' or '\”). Both styles
// share the pinned escape set (\\ \n \t \r plus either quote); the
// literal keeps its original quotes in Lit, so evaluation stays
// quote-agnostic. A raw newline inside, or input ending first, is an
// unterminated literal — never a silent span.
func (l *Lexer) scanString(quote byte, start int, startPos Pos) (Token, error) {
	l.off++
	l.col++
	for l.off < len(l.src) {
		d := l.src[l.off]
		if d == quote {
			l.off++
			l.col++
			return Token{Kind: String, Lit: l.src[start:l.off], Span: Span{Start: start, End: l.off}}, nil
		}
		if d == '\\' {
			if l.off+1 >= len(l.src) {
				break
			}
			e := l.src[l.off+1]
			switch e {
			case 'n', 't', 'r', '"', '\'', '\\':
				l.off += 2
				l.col += 2
				continue
			default:
				l.off += 2
				l.col += 2
				return Token{}, l.failf(start, startPos, "invalid escape '\\%c' in string literal", e)
			}
		}
		if d == '\n' || d == '\r' {
			return Token{}, l.failf(start, startPos, "unterminated string literal")
		}
		l.off++
		l.col++
	}
	return Token{}, l.failf(start, startPos, "unterminated string literal")
}

// Next returns the next token or the first lexer error.
func (l *Lexer) Next() (Token, error) {
	if err := l.skipSpaceAndComments(); err != nil {
		return Token{}, err
	}
	if l.off >= len(l.src) {
		off := l.off
		return Token{Kind: EOF, Span: Span{Start: off, End: off}}, nil
	}
	start := l.off
	startPos := l.pos()
	c := l.src[l.off]

	if isLetter(c) {
		for l.off < len(l.src) && (isLetter(l.src[l.off]) || isDigit(l.src[l.off])) {
			l.off++
			l.col++
		}
		lit := l.src[start:l.off]
		kind := Ident
		if k, ok := keywords[lit]; ok {
			kind = k
		}
		return Token{Kind: kind, Lit: lit, Span: Span{Start: start, End: l.off}}, nil
	}

	if isDigit(c) {
		for l.off < len(l.src) && isDigit(l.src[l.off]) {
			l.off++
			l.col++
		}
		// T2: decimal-only ints. Hex (0x/0X) and float (. e E) attempts
		// fail here with a positioned *Error instead of splitting into
		// adjacent tokens. Rune literals ('a') already fail via the
		// unexpected-byte branch below.
		if l.src[start] == '0' && l.off < len(l.src) && (l.src[l.off] == 'x' || l.src[l.off] == 'X') {
			return Token{}, l.failf(start, startPos, "hex integer literals not supported")
		}
		if l.off < len(l.src) && l.src[l.off] == '.' {
			return Token{}, l.failf(start, startPos, "float literals not supported")
		}
		if l.off < len(l.src) && (l.src[l.off] == 'e' || l.src[l.off] == 'E') {
			return Token{}, l.failf(start, startPos, "float literals not supported")
		}
		return Token{Kind: Int, Lit: l.src[start:l.off], Span: Span{Start: start, End: l.off}}, nil
	}

	if c == '"' || c == '\'' {
		return l.scanString(c, start, startPos)
	}

	// Two-character operators first (longest match).
	if l.off+1 < len(l.src) {
		two := l.src[l.off : l.off+2]
		switch two {
		case "==", "!=", "<=", ">=", "&&", "||", ":=":
			l.off += 2
			l.col += 2
			var kind Kind
			switch two {
			case "==":
				kind = Eq
			case "!=":
				kind = NotEq
			case "<=":
				kind = Le
			case ">=":
				kind = Ge
			case "&&":
				kind = And
			case "||":
				kind = Or
			case ":=":
				kind = Define
			}
			return Token{Kind: kind, Lit: two, Span: Span{Start: start, End: l.off}}, nil
		}
	}

	var kind Kind
	switch c {
	case '(':
		kind = LParen
	case ')':
		kind = RParen
	case '{':
		kind = LBrace
	case '}':
		kind = RBrace
	case '[':
		kind = LBracket
	case ']':
		kind = RBracket
	case ',':
		kind = Comma
	case ';':
		kind = Semicolon
	case ':':
		kind = Colon
	case '.':
		kind = Dot
	case '=':
		kind = Assign
	case '!':
		kind = Not
	case '+':
		kind = Plus
	case '-':
		kind = Minus
	case '*':
		kind = Star
	case '/':
		kind = Slash
	case '%':
		kind = Percent
	case '<':
		kind = Lt
	case '>':
		kind = Gt
	case '&':
		kind = Amp
	case '|':
		kind = Pipe
	default:
		if c >= 0x80 {
			return Token{}, l.failf(start, startPos, "forbidden non-ASCII byte 0x%02x", c)
		}
		return Token{}, l.failf(start, startPos, "unexpected byte %q", string([]byte{c}))
	}
	l.off++
	l.col++
	return Token{Kind: kind, Lit: l.src[start:l.off], Span: Span{Start: start, End: l.off}}, nil
}
