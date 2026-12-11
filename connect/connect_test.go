package connect

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestListenDial(t *testing.T) {
	l, err := Listen()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	args := l.Args()
	for _, arg := range args {
		if strings.ContainsFunc(arg, func(r rune) bool { return r < 0x20 }) {
			t.Fatalf("Args() = %q holds a control character", args)
		}
	}
	type dialed struct {
		conn net.Conn
		rest []string
		err  error
	}
	got := make(chan dialed, 1)
	go func() {
		conn, rest, err := Dial(context.Background(), append(args, "-flag", "value"))
		got <- dialed{conn, rest, err}
	}()
	_ = l.SetDeadline(time.Now().Add(5 * time.Second))
	parent, err := l.Accept()
	if err != nil {
		t.Fatalf("Accept: %v", err)
	}
	defer func() { _ = parent.Close() }()
	d := <-got
	if d.err != nil {
		t.Fatalf("Dial: %v", d.err)
	}
	defer func() { _ = d.conn.Close() }()
	if !slices.Equal(d.rest, []string{"-flag", "value"}) {
		t.Errorf("Dial returned the rest %q, want the helper's own arguments", d.rest)
	}
	if _, err := io.WriteString(d.conn, "hello"); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 5)
	if _, err := io.ReadFull(parent, b); err != nil || string(b) != "hello" {
		t.Fatalf("the parent read %q, %v, want what the helper wrote", b, err)
	}
	if _, ok := parent.(*net.UnixConn); !ok {
		t.Errorf("Accept returned a %T, want a *net.UnixConn", parent)
	}
}

// TestListenerCloseRemovesTheSocket checks that a Listener leaves nothing behind once closed.
func TestListenerCloseRemovesTheSocket(t *testing.T) {
	l, err := Listen()
	if err != nil {
		t.Fatal(err)
	}
	path := l.Args()[0]
	_ = l.Close()
	if _, err := os.Stat(filepath.Dir(path)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Stat of the socket's directory once closed = %v, want it removed", err)
	}
}

func TestListenerDeadline(t *testing.T) {
	l, err := Listen()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	_ = l.SetDeadline(time.Now().Add(-time.Second))
	if _, err := l.Accept(); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("Accept past the deadline = %v, want os.ErrDeadlineExceeded", err)
	}
	// A later deadline, and then none, wait again.
	_ = l.SetDeadline(time.Now().Add(time.Hour))
	_ = l.SetDeadline(time.Time{})
	accepted := make(chan error, 1)
	go func() {
		_, err := l.Accept()
		accepted <- err
	}()
	select {
	case err := <-accepted:
		t.Fatalf("Accept without a deadline returned %v at once", err)
	case <-time.After(50 * time.Millisecond):
	}
	_ = l.Close()
	if err := <-accepted; !errors.Is(err, net.ErrClosed) {
		t.Fatalf("Accept once closed = %v, want net.ErrClosed", err)
	}
}

func TestDialRefusesOtherArguments(t *testing.T) {
	for _, args := range [][]string{nil, {"relative/s"}, {""}} {
		if conn, _, err := Dial(context.Background(), args); !errors.Is(err, ErrUsage) {
			if conn != nil {
				_ = conn.Close()
			}
			t.Errorf("Dial of %q = %v, want ErrUsage", args, err)
		}
	}
}

func TestSplitArgs(t *testing.T) {
	l, err := Listen()
	if err != nil {
		t.Fatal(err)
	}
	args := l.Args()
	_ = l.Close()
	where, rest, err := SplitArgs(append(args, "clean"))
	if err != nil || !slices.Equal(where, args) || !slices.Equal(rest, []string{"clean"}) {
		t.Errorf("SplitArgs of %q and clean = %q, %q, %v; want them apart", args, where, rest, err)
	}
}
