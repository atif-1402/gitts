package ghapi

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestMarkThreadReadCallsPATCH(t *testing.T) {
	// This proves the real "Mark read" action hits the GitHub endpoint the
	// brief names: PATCH /notifications/threads/{id} with {"read": true}.
	var (
		mu     sync.Mutex
		method string
		path   string
		body   string
		auth   string
	)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		method = r.Method
		path = r.URL.String()
		body = string(b)
		auth = r.Header.Get("Authorization")
		mu.Unlock()
		w.WriteHeader(http.StatusResetContent) // 205, as GitHub returns
	}))
	defer srv.Close()

	c, err := New(Options{
		APIURL:    srv.URL,
		Token:     "tok",
		Transport: srv.Client().Transport,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := c.MarkThreadRead(context.Background(), "12345"); err != nil {
		t.Fatalf("MarkThreadRead: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if method != http.MethodPatch {
		t.Errorf("method = %s, want PATCH", method)
	}
	if path != "/notifications/threads/12345" {
		t.Errorf("path = %s, want /notifications/threads/12345", path)
	}
	if !strings.Contains(body, `"read":true`) {
		t.Errorf("body = %q, want JSON read:true", body)
	}
	if !strings.Contains(auth, "tok") {
		t.Errorf("auth header missing token: %q", auth)
	}
}

func TestMarkThreadReadRejectsEmptyID(t *testing.T) {
	c, err := New(Options{Token: "tok", APIURL: "https://api.github.invalid"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := c.MarkThreadRead(context.Background(), ""); err == nil {
		t.Fatal("expected error for empty thread id")
	}
}

func TestMarkThreadDoneCallsDELETE(t *testing.T) {
	var (
		mu     sync.Mutex
		method string
		path   string
	)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		method = r.Method
		path = r.URL.String()
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	c, err := New(Options{APIURL: srv.URL, Token: "tok", Transport: srv.Client().Transport})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := c.MarkThreadDone(context.Background(), "123"); err != nil {
		t.Fatalf("MarkThreadDone: %v", err)
	}
	mu.Lock()
	gotM, gotP := method, path
	mu.Unlock()
	if gotM != http.MethodDelete || gotP != "/notifications/threads/123" {
		t.Fatalf("got %s %s", gotM, gotP)
	}
}

func TestMarkThreadDone4xx(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"not found"}`))
	}))
	defer srv.Close()
	c, err := New(Options{APIURL: srv.URL, Token: "tok", Transport: srv.Client().Transport})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := c.MarkThreadDone(context.Background(), "123"); err == nil {
		t.Fatal("expected error")
	}
}

func TestUnsubscribeThreadCallsDELETE(t *testing.T) {
	var (
		mu     sync.Mutex
		method string
		path   string
	)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		method = r.Method
		path = r.URL.String()
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	c, err := New(Options{APIURL: srv.URL, Token: "tok", Transport: srv.Client().Transport})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := c.UnsubscribeThread(context.Background(), "123"); err != nil {
		t.Fatalf("UnsubscribeThread: %v", err)
	}
	mu.Lock()
	gotM, gotP := method, path
	mu.Unlock()
	if gotM != http.MethodDelete || gotP != "/notifications/threads/123/subscription" {
		t.Fatalf("got %s %s", gotM, gotP)
	}
}

func TestUnsubscribeThread5xx(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"message":"boom"}`))
	}))
	defer srv.Close()
	c, err := New(Options{APIURL: srv.URL, Token: "tok", Transport: srv.Client().Transport})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := c.UnsubscribeThread(context.Background(), "123"); err == nil {
		t.Fatal("expected error")
	}
}
