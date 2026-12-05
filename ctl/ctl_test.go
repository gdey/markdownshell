//go:build !windows

package ctl

import (
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestServer(t *testing.T) {
	var got []string
	s, err := Listen(func(caller any, req Request) Response {
		var a NameArgs
		json.Unmarshal(req.Args, &a)
		got = append(got, caller.(string)+":"+req.Cmd+":"+a.Name)
		return Done("v-" + a.Name)
	})
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(s.Path())
	for path, want := range map[string]os.FileMode{dir: 0o700, s.Path(): 0o600} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != want {
			t.Errorf("%s: mode %o, want %o", path, perm, want)
		}
	}

	tok := s.Issue("blk")
	resp, err := Call(s.Path(), tok, "get", NameArgs{Name: "x"})
	if err != nil || !resp.OK || resp.Value != "v-x" || resp.V != Version {
		t.Errorf("get: %+v, %v", resp, err)
	}
	if resp, err := Call(s.Path(), "nope", "get", NameArgs{Name: "x"}); err != nil || resp.OK || resp.Code != Refused {
		t.Errorf("unknown token: %+v, %v", resp, err)
	}
	s.Revoke(tok)
	if resp, err := Call(s.Path(), tok, "get", NameArgs{Name: "y"}); err != nil || resp.OK || resp.Code != Refused {
		t.Errorf("revoked token: %+v, %v", resp, err)
	}

	// A request in another version is refused.
	tok = s.Issue("blk")
	conn, err := net.Dial("unix", s.Path())
	if err != nil {
		t.Fatal(err)
	}
	conn.Write([]byte(`{"v":2,"token":"` + tok + `","cmd":"get"}` + "\n"))
	var r Response
	if err := json.NewDecoder(conn).Decode(&r); err != nil || r.OK || r.Code != Refused {
		t.Errorf("v2: %+v, %v", r, err)
	}
	conn.Close()

	if len(got) != 1 || got[0] != "blk:get:x" {
		t.Errorf("handler saw %q", got)
	}

	if err := s.Close(); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("socket dir left behind: %v", err)
	}
	if _, err := Call(s.Path(), tok, "get", NameArgs{}); err == nil {
		t.Error("call after Close worked")
	}
}

func TestCallNotRunning(t *testing.T) {
	if _, err := Call("", "t", "get", nil); err != ErrNotRunning {
		t.Errorf("empty path: %v", err)
	}
	if _, err := Call(filepath.Join(t.TempDir(), "none.sock"), "t", "get", nil); !errors.Is(err, ErrNotRunning) {
		t.Errorf("no listener: %v", err)
	}
}

// opCaller is a Detached caller, as an operator is.
type opCaller struct{ name string }

func (opCaller) Detached() {}

// TestOperatorCalls checks hello without a token, that an operator's
// call doesn't wait behind a block's, and that events streams until
// the caller hangs up.
func TestOperatorCalls(t *testing.T) {
	release := make(chan struct{})
	hung := make(chan struct{})
	var srv *Server
	srv, err := Listen(func(caller any, req Request) Response {
		switch c := caller.(type) {
		case HelloCaller:
			var a HelloArgs
			json.Unmarshal(req.Args, &a)
			if a.Client != "bridge" {
				return Refuse("no")
			}
			data, _ := json.Marshal(HelloReply{Token: srv.Issue(opCaller{a.Client}), Level: "read"})
			return Done(string(data))
		case opCaller:
			if req.Cmd != CmdEvents {
				return Done(c.name + ":" + req.Cmd)
			}
			resp := Done("")
			resp.Stream = func(send func(any) error, closed <-chan struct{}) {
				for i := 1; ; i++ {
					if send(map[string]int{"n": i}) != nil {
						break
					}
					select {
					case <-closed:
						close(hung)
						return
					case <-time.After(10 * time.Millisecond):
					}
				}
			}
			return resp
		}
		// A block's call that waits, as a question does.
		<-release
		return Done("block")
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	if _, resp, err := Hello(srv.Path(), "other", 1); err != nil || resp.OK {
		t.Errorf("hello refused: %+v, %v", resp, err)
	}
	r, resp, err := Hello(srv.Path(), "bridge", 1)
	if err != nil || !resp.OK || r.Token == "" {
		t.Fatalf("hello: %+v, %+v, %v", r, resp, err)
	}

	blk := srv.Issue("blk")
	blockDone := make(chan Response, 1)
	go func() {
		resp, _ := Call(srv.Path(), blk, "ask", nil)
		blockDone <- resp
	}()
	time.Sleep(50 * time.Millisecond)
	// The block's call holds the loop; the operator's is answered.
	if resp, err := Call(srv.Path(), r.Token, CmdStatus, nil); err != nil || resp.Value != "bridge:status" {
		t.Errorf("operator call while a block waits: %+v, %v", resp, err)
	}
	st, err := Events(srv.Path(), r.Token)
	if err != nil {
		t.Fatal(err)
	}
	for want := 1; want <= 3; want++ {
		var ev map[string]int
		if err := st.Next(&ev); err != nil || ev["n"] != want {
			t.Fatalf("event %d: %v, %v", want, ev, err)
		}
	}
	st.Close()
	select {
	case <-hung:
	case <-time.After(5 * time.Second):
		t.Error("the stream didn't see the caller hang up")
	}
	close(release)
	if resp := <-blockDone; resp.Value != "block" {
		t.Errorf("block call: %+v", resp)
	}
	// hello with a token that isn't one is refused like any call.
	if resp, err := Call(srv.Path(), "nope", CmdHello, HelloArgs{Client: "bridge"}); err != nil || resp.OK {
		t.Errorf("hello with a bad token: %+v, %v", resp, err)
	}
}
