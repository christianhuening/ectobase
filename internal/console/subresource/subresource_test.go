// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package subresource

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apiserver/pkg/authentication/user"
	genericapirequest "k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/client-go/rest"
	"k8s.io/klog/v2"

	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	"github.com/ectobase/ectobase/internal/console"
)

// echo is a VM's side that prints what is typed.
type echo struct {
	b    chan []byte
	once sync.Once
	done chan struct{}
}

func newEcho() *echo { return &echo{b: make(chan []byte, 10), done: make(chan struct{})} }

func (e *echo) Read() ([]byte, error) {
	select {
	case b := <-e.b:
		return b, nil
	case <-e.done:
		return nil, io.EOF
	}
}
func (e *echo) Write(b []byte) error { e.b <- b; return nil }
func (e *echo) Close(*console.End)   { e.once.Do(func() { close(e.done) }) }

// responder answers as the API server's does.
type responder struct{ w http.ResponseWriter }

func (r responder) Object(int, runtime.Object) {}
func (r responder) Error(err error) {
	var s *apierrors.StatusError
	if !errors.As(err, &s) {
		s = apierrors.NewInternalError(err)
	}
	r.w.WriteHeader(int(s.ErrStatus.Code))
	s.ErrStatus.Kind, s.ErrStatus.APIVersion = "Status", "v1"
	_ = json.NewEncoder(r.w).Encode(s.ErrStatus)
}

// serve has s at an URL, where alice asks for the console of t/web.
func serve(t *testing.T, s *Storage) string {
	t.Helper()
	var handlers sync.WaitGroup
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handlers.Add(1)
		defer handlers.Done()
		ctx := genericapirequest.WithUser(genericapirequest.WithNamespace(r.Context(), "t"), &user.DefaultInfo{Name: "alice"})
		h, err := s.Connect(ctx, "web", nil, responder{w})
		if err != nil {
			t.Error(err)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(func() {
		srv.Close()
		// Once a web socket takes over the connection, httptest no longer
		// waits for its handler. Let it log the session before the next test.
		handlers.Wait()
	})
	return srv.URL
}

func echoes() *Storage {
	return &Storage{Limit: 500, Open: func(context.Context, string, string, url.Values) (*Session, error) {
		return &Session{Side: newEcho()}, nil
	}}
}

func dial(t *testing.T, url string) (*console.Conn, error) {
	t.Helper()
	c, err := console.Dial(t.Context(), &rest.Config{Host: url}, url)
	if err == nil {
		t.Cleanup(func() { c.Close(nil) })
	}
	return c, err
}

// A server takes as many sessions as its limit, and more once one of them is over.
func TestLimit(t *testing.T) {
	s := echoes()
	s.Limit = 2
	u := serve(t, s)
	first, err := dial(t, u)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dial(t, u); err != nil {
		t.Fatal(err)
	}
	if _, err := dial(t, u); !apierrors.IsTooManyRequests(err) || !strings.Contains(err.Error(), "too many consoles") {
		t.Fatalf("the third of two sessions: %v", err)
	}
	first.Close(nil)
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err = dial(t, u); err == nil {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("after one has ended: %v", err)
		}
	}
}

// A session ends after its time, whatever goes on in it. In production that is an hour.
func TestLifetime(t *testing.T) {
	if lifetime != time.Hour {
		t.Errorf("a session lasts %s", lifetime)
	}
	s := echoes()
	s.Lifetime = 300 * time.Millisecond
	c, err := dial(t, serve(t, s))
	if err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	for {
		if err := c.Write([]byte("x")); err != nil {
			break
		}
		if _, err = c.Read(); err != nil {
			break
		}
	}
	if err == nil {
		_, err = c.Read()
	}
	var end *console.End
	if !errors.As(err, &end) || end.Reason != runtimev1alpha1.ConsoleExpired {
		t.Fatalf("it ended with %v", err)
	}
	if d := time.Since(began); d < 200*time.Millisecond || d > 10*time.Second {
		t.Errorf("after %s", d)
	}
}

// A request that is no web socket opens nothing: a session would take the console over.
func TestNoWebSocket(t *testing.T) {
	s := echoes()
	s.Open = func(context.Context, string, string, url.Values) (*Session, error) {
		t.Error("a session was opened")
		return nil, errors.New("no")
	}
	resp, err := http.Get(serve(t, s))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("status %d", resp.StatusCode)
	}
}

type buffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *buffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *buffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

// Each session is one line in the log: who, which VM, when and how it ended. What was typed or
// shown is not in it, at the highest verbosity.
func TestLog(t *testing.T) {
	log := &buffer{}
	fs := flag.NewFlagSet("", flag.PanicOnError)
	klog.InitFlags(fs)
	_ = fs.Set("logtostderr", "false")
	_ = fs.Set("alsologtostderr", "false")
	_ = fs.Set("v", "10")
	klog.SetOutput(log)
	t.Cleanup(func() { _ = fs.Set("logtostderr", "true"); _ = fs.Set("v", "0"); klog.SetOutput(io.Discard) })

	lines := func(n int) []string {
		var got []string
		for range 500 {
			klog.Flush()
			got = nil
			for l := range strings.Lines(log.String()) {
				if strings.Contains(l, "Console session") { // client-go logs its requests at this verbosity
					got = append(got, l)
				}
			}
			if len(got) >= n {
				return got
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("the log has %q", got)
		return nil
	}
	c, err := dial(t, serve(t, echoes()))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Write([]byte("hunter2")); err != nil {
		t.Fatal(err)
	}
	if b, err := c.Read(); err != nil || string(b) != "hunter2" {
		t.Fatalf("%q %v", b, err)
	}
	c.Close(nil)
	lines(1)
	refuse := echoes()
	refuse.Open = func(context.Context, string, string, url.Values) (*Session, error) {
		return nil, &console.End{Reason: runtimev1alpha1.ConsoleUnreachable, Message: "the cell cannot be reached", Cause: errors.New("dial 10.0.0.7")}
	}
	if _, err := dial(t, serve(t, refuse)); err == nil || strings.Contains(err.Error(), "10.0.0.7") {
		t.Fatalf("refused with %v", err)
	}
	got := lines(2)
	if len(got) != 2 {
		t.Fatalf("%d lines: %q", len(got), got)
	}
	for i, wants := range [][]string{{`user="alice"`, `vm="t/web"`, `opened="20`, `lasted=`, `ended="the user left"`},
		{`user="alice"`, `vm="t/web"`, `ended="refused: Unreachable: the cell cannot be reached"`, "10.0.0.7"}} {
		for _, w := range wants {
			if !strings.Contains(got[i], w) {
				t.Errorf("line %d has no %s: %s", i, w, got[i])
			}
		}
	}
	if strings.Contains(log.String(), "hunter2") {
		t.Errorf("the log has what was typed: %s", log)
	}
}

// A server that stops ends its sessions at once, so that nothing waits for them.
func TestStops(t *testing.T) {
	s, stops := echoes(), make(chan struct{})
	s.stops = stops
	c, err := dial(t, serve(t, s))
	if err != nil {
		t.Fatal(err)
	}
	close(stops)
	ended := make(chan error, 1)
	go func() { _, err := c.Read(); ended <- err }()
	select {
	case err = <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the session goes on")
	}
	var end *console.End
	if !errors.As(err, &end) || end.Reason != runtimev1alpha1.ConsoleUnreachable {
		t.Errorf("it ended with %v", err)
	}
}
