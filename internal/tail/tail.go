// Package tail keeps the end of what a helper writes, where a failing helper says why.
package tail

import "unicode/utf8"

// Writer is an io.Writer that keeps the last Limit bytes written to it; it is not safe for concurrent use.
type Writer struct {
	// Limit is how many bytes it keeps.
	Limit   int
	buf     []byte
	dropped bool
}

// Write never fails; it forgets the oldest bytes once more than Limit have been written.
func (t *Writer) Write(p []byte) (int, error) {
	n := len(p)
	if len(p) > t.Limit {
		p = p[len(p)-t.Limit:]
		t.dropped = true
	}
	if over := len(t.buf) + len(p) - t.Limit; over > 0 {
		t.buf = t.buf[:copy(t.buf, t.buf[over:])]
		t.dropped = true
	}
	t.buf = append(t.buf, p...)
	return n, nil
}

// String returns what was kept, starting at a character boundary when the beginning was dropped.
func (t *Writer) String() string {
	b := t.buf
	if t.dropped {
		for i := 0; i < utf8.UTFMax-1 && len(b) > 0 && !utf8.RuneStart(b[0]); i++ {
			b = b[1:]
		}
	}
	return string(b)
}
