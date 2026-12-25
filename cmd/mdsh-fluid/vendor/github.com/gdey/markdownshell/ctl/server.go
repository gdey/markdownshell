package ctl

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"os"
	"sync"
	"time"
)

// MaxRequest is the longest request line the server reads.
const MaxRequest = 1 << 20

// readTimeout is how long a client has to send its request.
const readTimeout = 10 * time.Second

// Handler answers a call from caller, the value Issue was given for the
// call's token.
type Handler func(caller any, req Request) Response

// Server listens on the control socket.
type Server struct {
	ln      net.Listener
	dir     string
	path    string
	handler Handler

	mu     sync.Mutex
	tokens map[string]any

	// queue holds blocks' calls, read and waiting their turn: one
	// goroutine answers them, in the order they were read.
	queue chan call

	done chan struct{}
	wg   sync.WaitGroup
}

// call is a block's call waiting its turn.
type call struct {
	conn   net.Conn
	caller any
	req    Request
}

// Listen creates the socket in a new temp directory that only the
// current user can open, and starts serving calls with h.
func Listen(h Handler) (*Server, error) {
	ln, dir, path, err := listen()
	if err != nil {
		return nil, err
	}
	s := &Server{ln: ln, dir: dir, path: path, handler: h, tokens: map[string]any{}, queue: make(chan call), done: make(chan struct{})}
	s.wg.Add(2)
	go s.serve()
	go s.answerInTurn()
	return s, nil
}

// Path is the socket's path, for $MDSH_SOCK.
func (s *Server) Path() string { return s.path }

// Issue makes a new token for caller, for $MDSH_TOKEN. Calls made with
// it reach the handler with caller until Revoke.
func (s *Server) Issue(caller any) string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err) // crypto/rand doesn't fail
	}
	t := hex.EncodeToString(b[:])
	s.mu.Lock()
	s.tokens[t] = caller
	s.mu.Unlock()
	return t
}

// Revoke stops token working.
func (s *Server) Revoke(token string) {
	s.mu.Lock()
	delete(s.tokens, token)
	s.mu.Unlock()
}

// Close stops serving and removes the socket and its directory.
func (s *Server) Close() error {
	close(s.done)
	err := s.ln.Close()
	s.wg.Wait()
	os.RemoveAll(s.dir)
	return err
}

func (s *Server) serve() {
	defer s.wg.Done()
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			select {
			case <-s.done:
				return
			default:
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			time.Sleep(10 * time.Millisecond)
			continue
		}
		go s.handle(conn)
	}
}

// answerInTurn answers blocks' calls one at a time, in the order they
// were read.
func (s *Server) answerInTurn() {
	defer s.wg.Done()
	for {
		select {
		case <-s.done:
			return
		case c := <-s.queue:
			s.finish(c.conn, c.caller, c.req)
		}
	}
}

// handle reads conn's call and answers it: in turn, for a block's call,
// so blocks' calls are answered one at a time in the order they
// arrive, or on this goroutine for hello and an operator's call, which
// never wait behind a block's.
func (s *Server) handle(conn net.Conn) {
	caller, req, resp := s.read(conn)
	if resp != nil {
		s.write(conn, *resp)
		conn.Close()
		return
	}
	if _, ok := caller.(Detached); ok || req.Cmd == CmdHello {
		s.finish(conn, caller, req)
		return
	}
	select {
	case s.queue <- call{conn, caller, req}:
	case <-s.done:
		conn.Close()
	}
}

// finish answers req from caller on conn and closes it, once a stream,
// if the answer has one, ends.
func (s *Server) finish(conn net.Conn, caller any, req Request) {
	defer conn.Close()
	resp := s.handler(caller, req)
	if err := s.write(conn, resp); err != nil || resp.Stream == nil || !resp.OK {
		return
	}
	closed := make(chan struct{})
	go func() {
		// The caller sends nothing more: a read ends when it hangs
		// up.
		var b [1]byte
		for {
			if _, err := conn.Read(b[:]); err != nil {
				break
			}
		}
		close(closed)
	}()
	gone := make(chan struct{})
	go func() {
		select {
		case <-s.done:
		case <-closed:
		}
		close(gone)
	}()
	var mu sync.Mutex
	resp.Stream(func(v any) error {
		data, err := json.Marshal(v)
		if err != nil {
			return err
		}
		mu.Lock()
		defer mu.Unlock()
		conn.SetWriteDeadline(time.Now().Add(readTimeout))
		_, err = conn.Write(append(data, '\n'))
		return err
	}, gone)
}

func (s *Server) write(conn net.Conn, resp Response) error {
	resp.V = Version
	data, _ := json.Marshal(resp)
	conn.SetWriteDeadline(time.Now().Add(readTimeout))
	_, err := conn.Write(append(data, '\n'))
	return err
}

// read reads conn's call and finds who it is from. resp is set when the
// call is refused before it reaches the handler.
func (s *Server) read(conn net.Conn) (caller any, req Request, resp *Response) {
	refuse := func(format string, a ...any) (any, Request, *Response) {
		r := Refuse(format, a...)
		return nil, req, &r
	}
	if !sameUser(conn) {
		return refuse("the caller is not the user running mdsh")
	}
	conn.SetReadDeadline(time.Now().Add(readTimeout))
	r := bufio.NewReader(&limitReader{conn, MaxRequest})
	line, err := r.ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return refuse("no request: %v", err)
	}
	conn.SetReadDeadline(time.Time{})
	if err := json.Unmarshal(line, &req); err != nil {
		return refuse("bad request: %v", err)
	}
	if req.V != Version {
		return refuse("protocol version %d is not supported (mdsh speaks %d)", req.V, Version)
	}
	if req.Cmd == CmdHello && req.Token == "" {
		return HelloCaller{}, req, nil
	}
	s.mu.Lock()
	caller, ok := s.tokens[req.Token]
	s.mu.Unlock()
	if !ok || req.Token == "" {
		return refuse("the token is not one this run gave out, or its block has ended")
	}
	return caller, req, nil
}

// limitReader reads at most n bytes, then fails.
type limitReader struct {
	r net.Conn
	n int
}

func (l *limitReader) Read(p []byte) (int, error) {
	if l.n <= 0 {
		return 0, errors.New("request too long")
	}
	if len(p) > l.n {
		p = p[:l.n]
	}
	n, err := l.r.Read(p)
	l.n -= n
	return n, err
}
