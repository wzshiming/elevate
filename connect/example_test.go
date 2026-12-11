package connect_test

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/wzshiming/elevate"
	"github.com/wzshiming/elevate/connect"
)

// A launcher opens a Listener, passes its Args to the helper ahead of the helper's own, and takes the connection the helper makes with Dial.
func ExampleListen() {
	if len(os.Args) > 1 && os.Args[1] == "helper" {
		conn, rest, err := connect.Dial(context.Background(), os.Args[2:])
		if err != nil {
			os.Exit(2)
		}
		defer func() { _ = conn.Close() }()
		_, _ = fmt.Fprintf(conn, "running as an administrator with %q\n", rest)
		return
	}

	l, err := connect.Listen()
	if err != nil {
		return
	}
	defer func() { _ = l.Close() }()
	exe, err := os.Executable()
	if err != nil {
		return
	}
	proc, err := elevate.Launch(context.Background(), exe, append(append([]string{"helper"}, l.Args()...), "-v"))
	if err != nil {
		return
	}
	go func() {
		// A helper that exits without connecting must not leave Accept waiting.
		_ = proc.Wait()
		_ = l.Close()
	}()
	_ = l.SetDeadline(time.Now().Add(5 * time.Minute))
	conn, err := l.Accept()
	if err != nil {
		return
	}
	defer func() { _ = conn.Close() }()
	_, _ = io.Copy(os.Stdout, conn)
}
