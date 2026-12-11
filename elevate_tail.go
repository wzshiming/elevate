//go:build darwin || freebsd || linux

package elevate

import "unicode/utf8"

// stderrLimit is how many bytes of the launcher's standard error are kept: the end, where a failing helper says why.
const stderrLimit = 64 << 10

// tail is an io.Writer that keeps the last limit bytes written to it.
type tail struct {
	limit   int
	buf     []byte
	dropped bool
}

// Write never fails; it forgets the oldest bytes once more than limit have been written.
func (t *tail) Write(p []byte) (int, error) {
	n := len(p)
	if len(p) > t.limit {
		p = p[len(p)-t.limit:]
		t.dropped = true
	}
	if over := len(t.buf) + len(p) - t.limit; over > 0 {
		t.buf = t.buf[:copy(t.buf, t.buf[over:])]
		t.dropped = true
	}
	t.buf = append(t.buf, p...)
	return n, nil
}

// String returns what was kept, starting at a character boundary when the beginning was dropped.
func (t *tail) String() string {
	b := t.buf
	if t.dropped {
		for i := 0; i < utf8.UTFMax-1 && len(b) > 0 && !utf8.RuneStart(b[0]); i++ {
			b = b[1:]
		}
	}
	return string(b)
}
