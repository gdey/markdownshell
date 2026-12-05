package ctl

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"time"
)

// ErrNotRunning is Call's error when there is no run to call: the socket
// path is empty or nothing is listening on it.
var ErrNotRunning = errors.New("not running under mdsh")

// Call sends cmd with args to the socket at path, as the block that has
// token, and returns the answer. It waits as long as the run takes to
// answer, which for a question can be a while.
func Call(path, token, cmd string, args any) (Response, error) {
	if path == "" {
		return Response{}, ErrNotRunning
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return Response{}, err
	}
	req, err := json.Marshal(Request{V: Version, Token: token, Cmd: cmd, Args: raw})
	if err != nil {
		return Response{}, err
	}
	conn, err := dial(path)
	if err != nil {
		return Response{}, fmt.Errorf("%w: %v", ErrNotRunning, err)
	}
	defer conn.Close()
	conn.SetWriteDeadline(time.Now().Add(readTimeout))
	if _, err := conn.Write(append(req, '\n')); err != nil {
		return Response{}, err
	}
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return Response{}, fmt.Errorf("no answer from mdsh: %w", err)
	}
	var resp Response
	if err := json.Unmarshal(line, &resp); err != nil {
		return Response{}, fmt.Errorf("bad answer from mdsh: %w", err)
	}
	if !resp.OK && resp.Code == 0 {
		resp.Code = Refused
	}
	return resp, nil
}

// Hello asks the session at path to let client, process pid, attach as
// an operator. The session asks its person, so it can take a while. On
// yes the reply carries the operator's token; on no the response is
// refused and the reply is empty.
func Hello(path, client string, pid int) (HelloReply, Response, error) {
	resp, err := Call(path, "", CmdHello, HelloArgs{Client: client, PID: pid})
	if err != nil || !resp.OK {
		return HelloReply{}, resp, err
	}
	var r HelloReply
	if err := json.Unmarshal([]byte(resp.Value), &r); err != nil {
		return HelloReply{}, resp, fmt.Errorf("bad hello from mdsh: %w", err)
	}
	return r, resp, nil
}

// Stream is an open events call: one line of JSON per event, until
// Close or the session ends.
type Stream struct {
	conn net.Conn
	r    *bufio.Reader
}

// Events opens the events call at path with an operator's token. The
// session stops answering the token once the stream closes.
func Events(path, token string) (*Stream, error) {
	if path == "" {
		return nil, ErrNotRunning
	}
	req, err := json.Marshal(Request{V: Version, Token: token, Cmd: CmdEvents})
	if err != nil {
		return nil, err
	}
	conn, err := dial(path)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNotRunning, err)
	}
	conn.SetWriteDeadline(time.Now().Add(readTimeout))
	if _, err := conn.Write(append(req, '\n')); err != nil {
		conn.Close()
		return nil, err
	}
	st := &Stream{conn: conn, r: bufio.NewReader(conn)}
	line, err := st.r.ReadBytes('\n')
	if err != nil && len(line) == 0 {
		conn.Close()
		return nil, fmt.Errorf("no answer from mdsh: %w", err)
	}
	var resp Response
	if err := json.Unmarshal(line, &resp); err != nil {
		conn.Close()
		return nil, fmt.Errorf("bad answer from mdsh: %w", err)
	}
	if !resp.OK {
		conn.Close()
		return nil, fmt.Errorf("events: %s", resp.Error)
	}
	return st, nil
}

// Next reads the next event into v. It fails once the stream ends.
func (st *Stream) Next(v any) error {
	line, err := st.r.ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return err
	}
	return json.Unmarshal(line, v)
}

// Close hangs up.
func (st *Stream) Close() error { return st.conn.Close() }
