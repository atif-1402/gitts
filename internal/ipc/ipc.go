// Package ipc is the small unix-socket protocol between the daemon and the
// CLI/TUI. Messages are one JSON object per line (section 11): requests go
// client -> daemon, events/responses come back daemon -> client.
//
// The protocol is deliberately small. A client that only needs one answer
// sends a request and reads one line. A client that wants live updates sends
// {"op":"subscribe"} and then reads lines until the connection closes.
package ipc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Ops are the requests a client can send.
const (
	OpPing      = "ping"
	OpRefresh   = "refresh"
	OpSubscribe = "subscribe"
	OpStatus    = "status"
)

// Request is one line from a client.
type Request struct {
	Op string `json:"op"`
}

// Response is one line back to a one-shot client.
type Response struct {
	OK    bool           `json:"ok"`
	Error string         `json:"error,omitempty"`
	Data  map[string]any `json:"data,omitempty"`
}

// Event is a line broadcast to subscribers (and also the shape of a refresh
// response's data when useful).
type Event struct {
	Type string         `json:"type"` // "new", "refresh", "ready", "pong", "status"
	Time time.Time      `json:"time"`
	Data map[string]any `json:"data,omitempty"`
}

// Handler answers a request. It returns the response data and any error.
type Handler func(ctx context.Context, req Request) (map[string]any, error)

// Server listens on a unix socket and serves one request per connection.
// Subscribe connections stay open and receive broadcast events.
type Server struct {
	path    string
	handler Handler

	mu   sync.Mutex
	ln   net.Listener
	subs map[net.Conn]chan []byte
	wg   sync.WaitGroup
	quit chan struct{}
}

// NewServer builds a server bound to path. The handler runs for ping/refresh/
// status; subscribe is handled by the server itself.
func NewServer(path string, handler Handler) *Server {
	return &Server{
		path:    path,
		handler: handler,
		subs:    map[net.Conn]chan []byte{},
		quit:    make(chan struct{}),
	}
}

// Listen creates the socket. A stale socket from a dead daemon is removed;
// a live one is left alone so a second daemon cannot steal it.
func (s *Server) Listen() error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return fmt.Errorf("ipc mkdir: %w", err)
	}
	if err := s.removeStale(); err != nil {
		return err
	}
	ln, err := net.Listen("unix", s.path)
	if err != nil {
		return fmt.Errorf("ipc listen %s: %w", s.path, err)
	}
	if err := os.Chmod(s.path, 0o600); err != nil {
		_ = ln.Close()
		_ = os.Remove(s.path)
		return fmt.Errorf("ipc chmod: %w", err)
	}
	s.mu.Lock()
	s.ln = ln
	s.mu.Unlock()
	return nil
}

// removeStale removes path only when nothing is listening on it.
func (s *Server) removeStale() error {
	fi, err := os.Lstat(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("ipc stat %s: %w", s.path, err)
	}
	if fi.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("ipc path %s exists but is not a socket", s.path)
	}
	conn, err := net.DialTimeout("unix", s.path, 200*time.Millisecond)
	if err == nil {
		_ = conn.Close()
		return fmt.Errorf("ipc: another gitts daemon is already running (%s)", s.path)
	}
	if err := os.Remove(s.path); err != nil {
		return fmt.Errorf("ipc remove stale socket %s: %w", s.path, err)
	}
	return nil
}

// Serve accepts connections until ctx is cancelled or Close is called.
func (s *Server) Serve(ctx context.Context) error {
	s.mu.Lock()
	ln := s.ln
	s.mu.Unlock()
	if ln == nil {
		return fmt.Errorf("ipc: not listening")
	}

	go func() {
		<-ctx.Done()
		_ = s.Close()
	}()

	for {
		conn, err := ln.Accept()
		if err != nil {
			select {
			case <-s.quit:
				return nil
			default:
			}
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("ipc accept: %w", err)
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.handleConn(ctx, conn)
		}()
	}
}

// Broadcast sends an event to every subscribed client. Slow subscribers are
// dropped rather than allowed to block the daemon.
func (s *Server) Broadcast(ev Event) {
	ev.Time = time.Now().UTC()
	line, err := json.Marshal(ev)
	if err != nil {
		return
	}
	line = append(line, '\n')

	s.mu.Lock()
	defer s.mu.Unlock()
	for conn, ch := range s.subs {
		select {
		case ch <- line:
		default:
			// The subscriber is not keeping up; drop it so the daemon
			// never blocks on a dead reader.
			delete(s.subs, conn)
			close(ch)
			_ = conn.Close()
		}
	}
}

// Close stops accepting connections, drops subscribers and removes the socket.
func (s *Server) Close() error {
	s.mu.Lock()
	select {
	case <-s.quit:
		s.mu.Unlock()
		return nil
	default:
		close(s.quit)
	}
	ln := s.ln
	s.ln = nil
	for conn, ch := range s.subs {
		delete(s.subs, conn)
		close(ch)
		_ = conn.Close()
	}
	s.mu.Unlock()

	var err error
	if ln != nil {
		err = ln.Close()
	}
	s.wg.Wait()
	if removeErr := os.Remove(s.path); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) && err == nil {
		err = removeErr
	}
	return err
}

// handleConn serves one client connection.
func (s *Server) handleConn(ctx context.Context, conn net.Conn) {
	defer func() { _ = conn.Close() }()

	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 0, 4096), 64*1024)
	if !sc.Scan() {
		return
	}
	// A long-lived subscription should not inherit the handshake deadline.
	_ = conn.SetReadDeadline(time.Time{})

	var req Request
	if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
		s.writeJSON(conn, Response{OK: false, Error: "bad request: " + err.Error()})
		return
	}

	if req.Op == OpSubscribe {
		s.subscribe(ctx, conn)
		return
	}

	// One-shot request.
	rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	data, err := s.dispatch(rctx, req)
	if err != nil {
		s.writeJSON(conn, Response{OK: false, Error: err.Error()})
		return
	}
	s.writeJSON(conn, Response{OK: true, Data: data})
}

func (s *Server) dispatch(ctx context.Context, req Request) (map[string]any, error) {
	switch req.Op {
	case OpPing:
		return map[string]any{"pong": true}, nil
	case OpRefresh, OpStatus:
		if s.handler == nil {
			return nil, fmt.Errorf("no handler for %q", req.Op)
		}
		return s.handler(ctx, req)
	default:
		return nil, fmt.Errorf("unknown op %q", req.Op)
	}
}

func (s *Server) subscribe(ctx context.Context, conn net.Conn) {
	ch := make(chan []byte, 32)
	s.mu.Lock()
	// Re-check: Close may have run while we were reading the request.
	select {
	case <-s.quit:
		s.mu.Unlock()
		return
	default:
	}
	s.subs[conn] = ch
	s.mu.Unlock()

	// Send an initial ack so the client knows it's subscribed.
	ack, _ := json.Marshal(Event{Type: "subscribed", Time: time.Now().UTC()})
	_, _ = conn.Write(append(ack, '\n'))

	for {
		select {
		case <-ctx.Done():
			s.dropSub(conn)
			return
		case line, ok := <-ch:
			if !ok {
				return
			}
			_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if _, err := conn.Write(line); err != nil {
				s.dropSub(conn)
				return
			}
		}
	}
}

func (s *Server) dropSub(conn net.Conn) {
	s.mu.Lock()
	ch, ok := s.subs[conn]
	if ok {
		delete(s.subs, conn)
		close(ch)
	}
	s.mu.Unlock()
	_ = conn.Close()
}

func (s *Server) writeJSON(conn net.Conn, v any) {
	_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	line, err := json.Marshal(v)
	if err != nil {
		return
	}
	_, _ = conn.Write(append(line, '\n'))
}

// Call sends a one-shot request to the daemon at path and returns the
// response. It is what `gitts refresh` and `gitts test --daemon` use.
func Call(ctx context.Context, path string, req Request) (*Response, error) {
	d := net.Dialer{Timeout: 2 * time.Second}
	conn, err := d.DialContext(ctx, "unix", path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close() }()

	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	line, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	if _, err := conn.Write(append(line, '\n')); err != nil {
		return nil, err
	}

	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 0, 4096), 256*1024)
	if !sc.Scan() {
		if err := sc.Err(); err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("daemon closed the connection")
	}
	var resp Response
	if err := json.Unmarshal(sc.Bytes(), &resp); err != nil {
		return nil, fmt.Errorf("bad response: %w", err)
	}
	return &resp, nil
}

// Available reports whether a daemon socket is accepting connections.
func Available(path string) bool {
	conn, err := net.DialTimeout("unix", path, 200*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}
