// LineTable maps byte offsets to 1-based line/column positions.
//
// LineTable is the single shared resolver behind every positioned
// error: lexer scan positions, parser failures, checker refusals,
// budget refusals, and runtime faults all resolve through it, so
// multi-line programs report real lines everywhere instead of the
// old single-line projection. Column counts bytes from the line
// start — the same bytes-not-runes contract string values carry —
// never rune counts.
//
// Newline accounting mirrors the scanner (skipSpaceAndComments):
// CRLF collapses to one break, a lone CR breaks too. Offsets outside
// the source clamp: negatives to zero, past-the-end to EOF.
package lexer

import "sort"

// LineTable is an immutable line-start index over one source text.
type LineTable struct {
	src    string
	starts []int
}

// NewLineTable indexes src for offset resolution.
func NewLineTable(src string) LineTable {
	starts := []int{0}
	for idx := 0; idx < len(src); idx++ {
		switch src[idx] {
		case '\r':
			if idx+1 < len(src) && src[idx+1] == '\n' {
				idx++
			}
			starts = append(starts, idx+1)
		case '\n':
			starts = append(starts, idx+1)
		}
	}
	return LineTable{src: src, starts: starts}
}

// Resolve maps a byte offset to its 1-based line/column position,
// clamping out-of-range offsets into the source.
func (table LineTable) Resolve(offset int) Pos {
	if offset < 0 {
		offset = 0
	}
	if offset > len(table.src) {
		offset = len(table.src)
	}
	line := sort.Search(len(table.starts), func(idx int) bool {
		return table.starts[idx] > offset
	}) - 1
	if line < 0 {
		line = 0
	}
	return Pos{Offset: offset, Line: line + 1, Column: offset - table.starts[line] + 1}
}
