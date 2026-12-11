package runtime

import (
	"context"
	"testing"

	"github.com/Seinra/ariadne/internal/budget"
	"github.com/Seinra/ariadne/internal/lexer"
	"github.com/Seinra/ariadne/internal/parser"
)

// TestDecodedLenMirrorsEvalString pins the T8 parity: the Mem
// pre-charge (decodedLen) and the decoder (evalString) must agree
// byte-for-byte, so a future escape added to one side breaks this
// test instead of silently drifting Mem accounting.
func TestDecodedLenMirrorsEvalString(t *testing.T) {
	raws := []string{`""`, `"a"`, `"a\nb"`, `"a\tb"`, `"a\"b"`, `"a\\b"`, `"a\rb"`, `''`, `'a'`, `'a\nb'`, `'it\'s'`, `'say "hi"'`}
	for _, raw := range raws {
		m := &machine{
			ctx:     context.Background(),
			tracker: budget.New(budget.Budget{Steps: 100, Mem: 1 << 20}, ""),
			top:     &frame{vars: map[string]Value{}},
			lines:   lexer.NewLineTable(""),
		}
		m.cur = m.top
		got, err := m.evalString(&parser.StringLit{Value: raw})
		if err != nil {
			t.Fatalf("evalString(%q) unexpected error: %v", raw, err)
		}
		s, ok := got.(String)
		if !ok {
			t.Fatalf("evalString(%q) = %#v, want String", raw, got)
		}
		if int64(len(s)) != decodedLen(raw) {
			t.Fatalf("decodedLen(%q) = %d, eval produced %d bytes",
				raw, decodedLen(raw), len(s))
		}
	}
}
