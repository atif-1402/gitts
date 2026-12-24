package ipc

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPingRefreshStatus(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "gitts.sock")
	srv := NewServer(sock, func(_ context.Context, req Request) (map[string]any, error) {
		switch req.Op {
		case OpRefresh:
			return map[string]any{"fetched": 2, "new": 1, "total": 5, "unread": 1}, nil
		case OpStatus:
			return map[string]any{"total": 5, "unread": 1}, nil
		default:
			return nil, nil
		}
	})
	if err := srv.Listen(); err != nil {
		t.Fatalf("Listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = srv.Serve(ctx) }()
	t.Cleanup(func() { _ = srv.Close() })

	resp, err := Call(context.Background(), sock, Request{Op: OpPing})
	if err != nil {
		t.Fatalf("ping: %v", err)
	}
	if !resp.OK || resp.Data["pong"] != true {
		t.Fatalf("ping resp = %+v", resp)
	}

	resp, err = Call(context.Background(), sock, Request{Op: OpRefresh})
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if !resp.OK || int(resp.Data["new"].(float64)) != 1 {
		t.Fatalf("refresh resp = %+v", resp)
	}

	resp, err = Call(context.Background(), sock, Request{Op: OpStatus})
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if !resp.OK || int(resp.Data["total"].(float64)) != 5 {
		t.Fatalf("status resp = %+v", resp)
	}
}

func TestSubscribeBroadcast(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "gitts.sock")
	srv := NewServer(sock, func(_ context.Context, _ Request) (map[string]any, error) { return map[string]any{}, nil })
	if err := srv.Listen(); err != nil {
		t.Fatalf("Listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = srv.Serve(ctx) }()
	t.Cleanup(func() { _ = srv.Close() })

	conn, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = conn.Close() }()
	if err := json.NewEncoder(conn).Encode(Request{Op: OpSubscribe}); err != nil {
		t.Fatalf("write: %v", err)
	}

	dec := json.NewDecoder(conn)
	var ack Event
	if err := dec.Decode(&ack); err != nil {
		t.Fatalf("ack: %v", err)
	}
	if ack.Type != "subscribed" {
		t.Fatalf("ack = %+v", ack)
	}

	srv.Broadcast(Event{Type: "refresh", Data: map[string]any{"new": 3}})

	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	var ev Event
	if err := dec.Decode(&ev); err != nil {
		t.Fatalf("event: %v", err)
	}
	if ev.Type != "refresh" {
		t.Fatalf("event = %+v", ev)
	}
	if int(ev.Data["new"].(float64)) != 3 {
		t.Fatalf("event data = %+v", ev.Data)
	}
}

func TestRefuseLiveSocket(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "gitts.sock")

	// Live socket: a real server is listening.
	live := NewServer(sock, func(context.Context, Request) (map[string]any, error) { return map[string]any{"pong": true}, nil })
	if err := live.Listen(); err != nil {
		t.Fatalf("live listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		_ = live.Serve(ctx)
		close(done)
	}()

	// A second server must refuse to steal the live socket.
	other := NewServer(sock, func(context.Context, Request) (map[string]any, error) { return nil, nil })
	err := other.Listen()
	if err == nil {
		_ = other.Close()
		cancel()
		<-done
		t.Fatal("expected error when socket is already live")
	}

	cancel()
	_ = live.Close()
	<-done
}

func TestStaleSocketIsRemoved(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "gitts.sock")

	// Create a real unix socket file, then leave it behind with no listener.
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ul := ln.(*net.UnixListener)
	ul.SetUnlinkOnClose(false)
	_ = ln.Close()
	// The socket file exists but nobody is listening: stale.
	if _, err := os.Stat(sock); err != nil {
		t.Fatalf("expected stale socket file: %v", err)
	}

	srv := NewServer(sock, func(context.Context, Request) (map[string]any, error) { return map[string]any{"pong": true}, nil })
	if err := srv.Listen(); err != nil {
		t.Fatalf("Listen should clean stale socket: %v", err)
	}
	defer func() { _ = srv.Close() }()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = srv.Serve(ctx) }()
	resp, err := Call(context.Background(), sock, Request{Op: OpPing})
	if err != nil {
		t.Fatalf("ping after stale cleanup: %v", err)
	}
	if !resp.OK {
		t.Fatalf("resp = %+v", resp)
	}
}
