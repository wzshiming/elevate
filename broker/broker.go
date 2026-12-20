// Package broker starts helpers with administrator privileges without the system's prompt: a Server, run by a service
// that has them, starts a program for the users it trusts, and a Client asks it to.
//
// A program installs the service once, behind the prompt, and has the service run Server.Serve on a socket in a
// directory that only administrators can write to. The Server runs the executable it is given as it is, wherever it is:
// it does not check who may write to it, so whoever can replace it can have the service run anything with the
// service's privileges. A program that wants to keep that from its users installs the service with a copy of its
// executable in a directory that only administrators can write to. From then on the program can
// launch its helpers with
//
//	elevate.Fallback(broker.Client{Path: socket}.Launch, elevate.Prompt())
//
// in place of elevate.Launch, as the Launch of helper.Launcher: each helper starts through the service, and behind the
// prompt when the service cannot start it, as when it is not installed, or when the program is not the same build as the
// executable the service runs: the Client sends the SHA-256 digest of the executable it asks for, and the Server refuses one
// that differs from its own, so that a program updated without the service puts up the prompt rather than run the older
// helper. The Server never runs anything but its executable, with arguments that begin with one of its Commands.
//
// The socket is a Unix socket, which windows has from Windows 10 1803 and Windows Server 2019 on. The Server lets in only
// the Users it lists: on Unix it checks the user ID of the process at the other end of each connection, and on windows
// the access list of the socket, which Listen makes, lets them in alone, and the Server checks the account of the process
// at the other end as well.
package broker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/wzshiming/elevate"
	"github.com/wzshiming/elevate/internal/tail"
)

// ErrRefused reports that the Server refused to start the helper: the user of the Client is not one of its Users, or
// the helper's first argument is not one of its Commands.
var ErrRefused = errors.New("broker: refused by the service")

// ErrMismatch reports that the executable the Client asked for is not the build the Server runs, as after the program
// was updated and the service was not.
var ErrMismatch = errors.New("broker: the service runs another build of the executable")

const (
	// requestTimeout bounds how long the Server waits for the request of a connection.
	requestTimeout = 10 * time.Second
	// maxRequest bounds the size of a request.
	maxRequest = 1 << 20
	// stderrLimit is how much of the end of a helper's standard error the Server reports.
	stderrLimit = 4 << 10
)

// Reasons of a reply that refuses a request.
const (
	reasonRefused  = "refused"
	reasonMismatch = "mismatch"
	reasonStart    = "start"
)

// request is what a Client sends: the digest of the executable it asks for and the helper's arguments.
type request struct {
	Digest string   `json:"sha256"`
	Args   []string `json:"args"`
}

// reply is what a Server sends: first whether the helper started, or why it did not, then, once it did, how it exited.
type reply struct {
	Started bool   `json:"started,omitempty"`
	Reason  string `json:"reason,omitempty"`
	Error   string `json:"error,omitempty"`
	Exited  bool   `json:"exited,omitempty"`
	Code    int    `json:"code,omitempty"`
	Stderr  string `json:"stderr,omitempty"`
}

// Server starts Executable for the Users it trusts, with arguments that begin with one of Commands.
type Server struct {
	// Executable is the absolute path of the program the Server runs. The Server does not check who may write to it:
	// whoever can runs what they put there with the Server's privileges. On Unix the directory of the socket the Server
	// listens on has to belong to the user the Server runs as and be writable by nobody else.
	Executable string
	// Commands are what the arguments of a helper may begin with.
	Commands []string
	// Users are who may ask for a helper: decimal user IDs on Unix, SIDs such as S-1-5-21-…-1001 on windows. None
	// refuses everyone.
	Users []string
}

// Serve starts helpers for the connections ln accepts until ctx ends, and returns ctx.Err() then, or the error that
// stopped it before: one of Executable or of ln. Helpers that started keep running when it returns.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	if !filepath.IsAbs(s.Executable) {
		return fmt.Errorf("broker: the executable %q is not an absolute path", s.Executable)
	}
	digest, err := fileDigest(s.Executable)
	if err != nil {
		return fmt.Errorf("broker: %w", err)
	}

	var mu sync.Mutex
	conns := map[net.Conn]struct{}{}
	stop := context.AfterFunc(ctx, func() {
		_ = ln.Close()
		mu.Lock()
		defer mu.Unlock()
		for c := range conns {
			_ = c.Close()
		}
	})
	defer stop()

	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			return fmt.Errorf("broker: accept: %w", err)
		}
		mu.Lock()
		if ctx.Err() != nil {
			mu.Unlock()
			_ = conn.Close()
			return ctx.Err()
		}
		conns[conn] = struct{}{}
		mu.Unlock()
		go func() {
			defer func() {
				mu.Lock()
				delete(conns, conn)
				mu.Unlock()
				_ = conn.Close()
			}()
			s.handle(conn, digest)
		}()
	}
}

// handle serves the request of conn, starting Executable when it is allowed, and reports how the helper exited.
func (s *Server) handle(conn net.Conn, digest string) {
	enc := json.NewEncoder(conn)
	refuse := func(reason string, err error) {
		_ = conn.SetWriteDeadline(time.Now().Add(requestTimeout))
		_ = enc.Encode(reply{Reason: reason, Error: err.Error()})
	}

	// The request is read before anything is refused: on windows, closing a connection with data left unread resets it,
	// which would lose the refusal on its way to the Client.
	_ = conn.SetReadDeadline(time.Now().Add(requestTimeout))
	var req request
	if err := json.NewDecoder(io.LimitReader(conn, maxRequest)).Decode(&req); err != nil {
		refuse(reasonRefused, fmt.Errorf("bad request: %w", err))
		return
	}
	_ = conn.SetReadDeadline(time.Time{})

	user, err := peerUser(conn)
	if err != nil {
		refuse(reasonRefused, fmt.Errorf("cannot tell who connected: %w", err))
		return
	}
	if !slices.Contains(s.Users, user) {
		refuse(reasonRefused, fmt.Errorf("user %s may not start helpers", user))
		return
	}
	if len(req.Args) == 0 || !slices.Contains(s.Commands, req.Args[0]) {
		refuse(reasonRefused, errors.New("the helper's arguments do not begin with a command the service allows"))
		return
	}
	if req.Digest != digest {
		refuse(reasonMismatch, errors.New("the executable differs from the one the service runs"))
		return
	}

	stderr := &tail.Writer{Limit: stderrLimit}
	cmd := exec.Command(s.Executable, req.Args...)
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		refuse(reasonStart, err)
		return
	}
	_ = enc.Encode(reply{Started: true})

	code := 0
	if err := cmd.Wait(); err != nil {
		code = -1
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		}
	}
	_ = conn.SetWriteDeadline(time.Now().Add(requestTimeout))
	_ = enc.Encode(reply{Exited: true, Code: code, Stderr: stderr.String()})
}

// Client asks the Server listening on the socket at Path for helpers.
type Client struct {
	// Path is the path of the socket.
	Path string
}

// Launch asks the Server to start its executable, which has to be the same build as exe, with args, and returns once
// the helper started: an elevate.Launcher. It fails with ErrRefused or ErrMismatch when the Server refuses, and with
// another error when it cannot reach the Server, as when the service is not installed or not running.
//
// Proc.Wait returns nil once the helper exited with code 0, an *elevate.ExitError for another code, and ctx.Err() as soon
// as ctx is done before the helper exits, which the helper outlives.
func (c Client) Launch(ctx context.Context, exe string, args []string) (elevate.Proc, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	digest, err := executableDigest(exe)
	if err != nil {
		return nil, fmt.Errorf("broker: %w", err)
	}
	var d net.Dialer
	if _, ok := ctx.Deadline(); !ok {
		d.Timeout = requestTimeout
	}
	conn, err := d.DialContext(ctx, "unix", c.Path)
	if err != nil {
		return nil, fmt.Errorf("broker: %w", err)
	}

	// Until the helper started, ctx ending ends the wait for the Server.
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	r, err := c.start(conn, request{Digest: digest, Args: args})
	if !stop() || ctx.Err() != nil {
		_ = conn.Close()
		return nil, ctx.Err()
	}
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})

	p := &proc{ctx: ctx, conn: conn, done: make(chan struct{})}
	go func() {
		p.err = p.read(r)
		close(p.done)
	}()
	return p, nil
}

// start sends req on conn and returns the decoder of the replies once the Server started the helper.
func (c Client) start(conn net.Conn, req request) (*json.Decoder, error) {
	_ = conn.SetDeadline(time.Now().Add(requestTimeout))
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return nil, fmt.Errorf("broker: send the request: %w", err)
	}
	dec := json.NewDecoder(conn)
	var r reply
	if err := dec.Decode(&r); err != nil {
		return nil, fmt.Errorf("broker: read the reply: %w", err)
	}
	switch {
	case r.Started:
		return dec, nil
	case r.Reason == reasonRefused:
		return nil, fmt.Errorf("%w: %s", ErrRefused, r.Error)
	case r.Reason == reasonMismatch:
		return nil, fmt.Errorf("%w: %s", ErrMismatch, r.Error)
	default:
		return nil, fmt.Errorf("broker: the service could not start the helper: %s", r.Error)
	}
}

// proc is a helper a Server started for a Client.
type proc struct {
	ctx  context.Context
	conn net.Conn
	// done closes once the Server reported how the helper exited, or the connection broke; err then holds the outcome.
	done chan struct{}
	err  error
	once sync.Once
	res  error
}

// read reads, from the replies of dec, how the helper exited.
func (p *proc) read(dec *json.Decoder) error {
	var r reply
	if err := dec.Decode(&r); err != nil {
		return fmt.Errorf("broker: lost the service before the helper exited: %w", err)
	}
	if !r.Exited {
		return errors.New("broker: the service sent no exit status")
	}
	if r.Code != 0 {
		return &elevate.ExitError{Code: r.Code, Stderr: r.Stderr}
	}
	return nil
}

// Wait reports how the helper ended, see Client.Launch; later calls return what the first one did.
func (p *proc) Wait() error {
	p.once.Do(func() {
		select {
		case <-p.done:
			p.res = p.err
		case <-p.ctx.Done():
			select {
			case <-p.done:
				p.res = p.err
			default:
				p.res = p.ctx.Err()
			}
		}
		_ = p.conn.Close()
	})
	return p.res
}

// digests caches the digest of each executable a Client asked for, by its path, as long as its size and modification
// time stay the same.
var digests sync.Map // string → cachedDigest

type cachedDigest struct {
	size    int64
	modTime time.Time
	digest  string
}

// executableDigest returns the SHA-256 digest of exe, found in PATH when it is a bare name and otherwise taken as given,
// as elevate.Launch finds it.
func executableDigest(exe string) (string, error) {
	path := exe
	if exe == "" || exe == filepath.Base(exe) {
		var err error
		if path, err = exec.LookPath(exe); err != nil {
			return "", err
		}
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if v, ok := digests.Load(path); ok {
		if c := v.(cachedDigest); c.size == info.Size() && c.modTime.Equal(info.ModTime()) {
			return c.digest, nil
		}
	}
	digest, err := fileDigest(path)
	if err != nil {
		return "", err
	}
	digests.Store(path, cachedDigest{size: info.Size(), modTime: info.ModTime(), digest: digest})
	return digest, nil
}

// fileDigest returns the SHA-256 digest of the file at path, in hexadecimal.
func fileDigest(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
