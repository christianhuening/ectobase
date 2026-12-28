// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package computelet

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/rest"
	crfake "sigs.k8s.io/controller-runtime/pkg/client/fake"

	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	"github.com/ectobase/ectobase/eri/eristatus"
	"github.com/ectobase/ectobase/eri/fake"
	machinev1alpha1 "github.com/ectobase/ectobase/eri/gen/ectobase/eri/machine/v1alpha1"
	"github.com/ectobase/ectobase/internal/cellpki"
	"github.com/ectobase/ectobase/internal/console"
)

// consoleRuntime is a machine runtime whose consoles do what the test says.
type consoleRuntime struct {
	machinev1alpha1.UnimplementedMachineRuntimeServer
	session func(ref *machinev1alpha1.MachineRef, stream machinev1alpha1.MachineRuntime_ConsoleServer) error
	opened  atomic.Int32
	ended   chan struct{}
}

func (r *consoleRuntime) Console(stream machinev1alpha1.MachineRuntime_ConsoleServer) error {
	r.opened.Add(1)
	defer func() { r.ended <- struct{}{} }()
	m, err := stream.Recv()
	if err != nil {
		return err
	}
	return r.session(m.GetStart().GetRef(), stream)
}

// echoConsole is a guest that prints what is typed.
func echoConsole(_ *machinev1alpha1.MachineRef, stream machinev1alpha1.MachineRuntime_ConsoleServer) error {
	if err := stream.SendHeader(nil); err != nil {
		return err
	}
	for {
		m, err := stream.Recv()
		if err != nil {
			return err
		}
		if err := stream.Send(&machinev1alpha1.ConsoleResponse{Stdout: m.GetStdin()}); err != nil {
			return err
		}
	}
}

// consoleHost is a running console server of testHost, which has the instance ns/web.
type consoleHost struct {
	ca      *cellpki.CA
	runtime *consoleRuntime
	server  *consoleServer
	stop    context.CancelFunc
}

func newCA(t *testing.T) *cellpki.CA {
	t.Helper()
	ca, err := cellpki.NewCA("cell-a", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return ca
}

func runtimeScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	s := runtime.NewScheme()
	if err := runtimev1alpha1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	return s
}

// issued is what cellpki returned.
func issued(t *testing.T) func(cert, key []byte, err error) (certPEM, keyPEM []byte) {
	return func(cert, key []byte, err error) ([]byte, []byte) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return cert, key
	}
}

func startConsoles(t *testing.T, change ...func(*consoleServer)) *consoleHost {
	t.Helper()
	h := &consoleHost{ca: newCA(t), runtime: &consoleRuntime{session: echoConsole, ended: make(chan struct{}, 100)}}
	crt, key := issued(t)(h.ca.Hypervisor(testHost))
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	h.server = &consoleServer{host: testHost, address: l.Addr().String(), openTimeout: 10 * time.Second,
		config:   &rest.Config{TLSClientConfig: rest.TLSClientConfig{CAData: h.ca.PEM, CertData: crt, KeyData: key}},
		reader:   crfake.NewClientBuilder().WithScheme(runtimeScheme(t)).WithObjects(boundInstance()).Build(),
		machines: machinev1alpha1.NewMachineRuntimeClient(fake.Serve(t, func(s *grpc.Server) { machinev1alpha1.RegisterMachineRuntimeServer(s, h.runtime) }))}
	for _, c := range change {
		c(h.server)
	}
	_ = l.Close()
	ctx, cancel := context.WithCancel(t.Context())
	h.stop = cancel
	done := make(chan error, 1)
	go func() { done <- h.server.Start(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	for range 200 {
		c, err := net.Dial("tcp", h.server.address)
		if err == nil {
			_ = c.Close()
			return h
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the console server does not listen")
	return nil
}

// dial opens a console with a certificate, which nil leaves out.
func (h *consoleHost) dial(t *testing.T, crt, key []byte, path string) (*console.Conn, error) {
	t.Helper()
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(h.ca.PEM)
	cfg := &tls.Config{InsecureSkipVerify: true, VerifyConnection: func(s tls.ConnectionState) error { // a host's certificate has no address
		_, err := s.PeerCertificates[0].Verify(x509.VerifyOptions{Roots: roots})
		return err
	}}
	if crt != nil {
		pair, err := tls.X509KeyPair(crt, key)
		if err != nil {
			t.Fatal(err)
		}
		cfg.Certificates = []tls.Certificate{pair}
	}
	c, err := console.DialTLS(t.Context(), cfg, "https://"+h.server.address+path)
	if err == nil {
		t.Cleanup(func() { c.Close(nil) })
	}
	return c, err
}

const webConsole = "/console/ns/web?uid=ci-web"

// asCell opens a console as the API server of the cell.
func (h *consoleHost) asCell(t *testing.T, path string) (*console.Conn, error) {
	t.Helper()
	crt, key := issued(t)(h.ca.Serving(nil, nil))
	return h.dial(t, crt, key, path)
}

func TestConsole(t *testing.T) {
	h := startConsoles(t)
	h.runtime.session = func(ref *machinev1alpha1.MachineRef, stream machinev1alpha1.MachineRuntime_ConsoleServer) error {
		if ref.GetId() != "ci-web" || ref.GetMachineId() != "m-web" || ref.GetEpoch() != 1 {
			return status.Errorf(codes.InvalidArgument, "%v", ref)
		}
		return echoConsole(ref, stream)
	}
	c, err := h.asCell(t, webConsole)
	if err != nil {
		t.Fatal(err)
	}
	const raw = "\x00\x03\x1b[A\xff\r\n"
	if err := c.Write([]byte(raw)); err != nil {
		t.Fatal(err)
	}
	if b, err := c.Read(); err != nil || string(b) != raw {
		t.Errorf("read %q, %v", b, err)
	}
	c.Close(nil)
	select {
	case <-h.runtime.ended:
	case <-time.After(5 * time.Second):
		t.Error("the user left, and the session at the runtime stayed")
	}
}

// Nobody but the API server of the host's cell opens a console at the host.
// The last keys before the user leaves reach the VM, also while it prints.
func TestConsoleKeepsTheLastKeys(t *testing.T) {
	h := startConsoles(t)
	got := make(chan string, 1)
	h.runtime.session = func(_ *machinev1alpha1.MachineRef, stream machinev1alpha1.MachineRuntime_ConsoleServer) error {
		if err := stream.SendHeader(nil); err != nil {
			return err
		}
		all := ""
		for {
			m, err := stream.Recv()
			if err != nil {
				got <- all
				return nil
			}
			all += string(m.GetStdin())
			time.Sleep(100 * time.Microsecond)
			_ = stream.Send(&machinev1alpha1.ConsoleResponse{Stdout: bytes.Repeat([]byte("x"), 100)})
		}
	}
	want := strings.Repeat("k", 200)
	for range 20 {
		c, err := h.asCell(t, webConsole)
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			for err := error(nil); err == nil; _, err = c.Read() {
			}
		}()
		for _, k := range []byte(want) {
			if err := c.Write([]byte{k}); err != nil {
				t.Fatal(err)
			}
		}
		c.Close(nil)
		if s := <-got; s != want {
			t.Errorf("the VM got %d of %d keys", len(s), len(want))
		}
	}
}

func TestConsoleTakesOnlyTheAPIServerOfItsCell(t *testing.T) {
	h := startConsoles(t)
	for who, cert := range map[string]func() (crt, key []byte, err error){
		"a cell admin":                           func() ([]byte, []byte, error) { return h.ca.Client("alice") },
		"the host itself":                        func() ([]byte, []byte, error) { return h.ca.Hypervisor(testHost) },
		"another host":                           func() ([]byte, []byte, error) { return h.ca.Hypervisor("host-b") },
		"the API server's name in a group":       func() ([]byte, []byte, error) { return h.ca.Client(console.ServerName, "ectobase:cell-admins") },
		"the cell's agent":                       func() ([]byte, []byte, error) { return h.ca.CellAgent() },
		"central's console, of the wrong CA too": func() ([]byte, []byte, error) { return h.ca.CentralConsole() },
	} {
		crt, key := issued(t)(cert())
		_, err := h.dial(t, crt, key, webConsole)
		if !apierrors.IsForbidden(err) || !strings.Contains(err.Error(), `"ectobase-cell-apiserver"`) {
			t.Errorf("%s: %v", who, err)
		}
		leaf := func() *x509.Certificate { p, _ := tls.X509KeyPair(crt, key); return p.Leaf }()
		if err != nil && !strings.Contains(err.Error(), leaf.Subject.CommonName) {
			t.Errorf("%s: the refusal does not say which name it got: %v", who, err)
		}
	}
	other := newCA(t)
	crt, key := issued(t)(other.Serving(nil, nil))
	if _, err := h.dial(t, crt, key, webConsole); err == nil || apierrors.IsForbidden(err) {
		t.Errorf("the API server of another cell: %v", err)
	}
	if _, err := h.dial(t, nil, nil, webConsole); err == nil || apierrors.IsForbidden(err) {
		t.Errorf("without a certificate: %v", err)
	}
	if n := h.runtime.opened.Load(); n != 0 {
		t.Errorf("%d sessions were opened at the runtime", n)
	}
}

// A console is that of one instance, bound to this host. Nothing else is served.
func TestConsoleOfThisHostOnly(t *testing.T) {
	elsewhere := boundInstance(func(i *runtimev1alpha1.MachineInstance) { i.Name, i.UID, i.Spec.HostRef.Name = "db", "ci-db", "host-b" })
	h := startConsoles(t, func(s *consoleServer) {
		s.reader = crfake.NewClientBuilder().WithScheme(runtimeScheme(t)).WithObjects(boundInstance(), elsewhere).Build()
	})
	for path, code := range map[string]int32{
		"/console/ns/web?uid=another":     http.StatusConflict,
		"/console/ns/web":                 http.StatusConflict,
		"/console/ns/gone?uid=ci-web":     http.StatusConflict,
		"/console/other/web?uid=ci-web":   http.StatusConflict,
		"/console/ns/db?uid=ci-db":        http.StatusConflict,
		"/console/ns/web/more?uid=ci-web": http.StatusNotFound,
		"/metrics":                        http.StatusNotFound,
	} {
		_, err := h.asCell(t, path)
		var s *apierrors.StatusError
		if errors.As(err, &s) && s.ErrStatus.Code == code {
			continue
		}
		if code != http.StatusNotFound || err == nil { // the mux answers without a Status
			t.Errorf("%s: %v", path, err)
		}
	}
	crt, key := issued(t)(h.ca.Serving(nil, nil))
	pair, err := tls.X509KeyPair(crt, key)
	if err != nil {
		t.Fatal(err)
	}
	plain := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true, Certificates: []tls.Certificate{pair}}}}
	resp, err := plain.Get("https://" + h.server.address + webConsole)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("a request that is no web socket: status %d", resp.StatusCode)
	}
	if n := h.runtime.opened.Load(); n != 0 {
		t.Errorf("%d sessions were opened at the runtime", n)
	}
}

// What the runtime says, before a session is open and after.
func TestConsoleEnds(t *testing.T) {
	h := startConsoles(t)
	for _, tt := range []struct {
		err            error
		refused, ended runtimev1alpha1.ConsoleReason
	}{
		{eristatus.StaleEpoch("x"), runtimev1alpha1.ConsoleMoved, runtimev1alpha1.ConsoleMoved},
		{eristatus.ConsoleTakenOver("x"), runtimev1alpha1.ConsoleTakenOver, runtimev1alpha1.ConsoleTakenOver},
		{status.Error(codes.NotFound, "x"), runtimev1alpha1.ConsoleNotRunning, runtimev1alpha1.ConsoleUnreachable},
		{status.Error(codes.FailedPrecondition, "x"), runtimev1alpha1.ConsoleNotRunning, runtimev1alpha1.ConsoleNotRunning},
		{status.Error(codes.Unavailable, "x"), runtimev1alpha1.ConsoleUnreachable, runtimev1alpha1.ConsoleUnreachable},
		{status.Error(codes.Unimplemented, "x"), runtimev1alpha1.ConsoleUnsupported, runtimev1alpha1.ConsoleUnsupported},
		{status.Error(codes.Internal, "secret of 10.0.0.7"), runtimev1alpha1.ConsoleUnreachable, runtimev1alpha1.ConsoleUnreachable},
	} {
		h.runtime.session = func(*machinev1alpha1.MachineRef, machinev1alpha1.MachineRuntime_ConsoleServer) error { return tt.err }
		var end *console.End
		if _, err := h.asCell(t, webConsole); !errors.As(console.Below("host", err), &end) || end.Reason != tt.refused || strings.Contains(end.Message, "10.0.0.7") {
			t.Errorf("%v before the session: %v", tt.err, err)
		}
		h.runtime.session = func(_ *machinev1alpha1.MachineRef, stream machinev1alpha1.MachineRuntime_ConsoleServer) error {
			_ = stream.SendHeader(nil)
			return tt.err
		}
		c, err := h.asCell(t, webConsole)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Read(); !errors.As(err, &end) || end.Reason != tt.ended || strings.Contains(end.Message, "10.0.0.7") {
			t.Errorf("%v in the session: %v", tt.err, err)
		}
	}
}

// A silent guest has a console at once, and a runtime that does not answer refuses it in the end.
func TestConsoleIsOpenWithTheHeaders(t *testing.T) {
	h := startConsoles(t, func(s *consoleServer) { s.openTimeout = 300 * time.Millisecond })
	c, err := h.asCell(t, webConsole)
	if err != nil {
		t.Fatalf("a guest that prints nothing: %v", err)
	}
	time.Sleep(500 * time.Millisecond) // the time to open is not that of the session
	if err := c.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	if b, err := c.Read(); err != nil || string(b) != "x" {
		t.Errorf("%q, %v", b, err)
	}
	h.runtime.session = func(_ *machinev1alpha1.MachineRef, stream machinev1alpha1.MachineRuntime_ConsoleServer) error {
		<-stream.Context().Done()
		return stream.Context().Err()
	}
	began := time.Now()
	var end *console.End
	if _, err := h.asCell(t, webConsole); !errors.As(console.Below("host", err), &end) || end.Reason != runtimev1alpha1.ConsoleUnreachable {
		t.Errorf("a runtime that does not answer: %v", err)
	}
	if d := time.Since(began); d > 5*time.Second {
		t.Errorf("it was refused after %s", d)
	}
}

// A runtime that does not take the input holds back who types, and not the output.
func TestConsoleHoldsBackInput(t *testing.T) {
	h := startConsoles(t)
	h.runtime.session = func(_ *machinev1alpha1.MachineRef, stream machinev1alpha1.MachineRuntime_ConsoleServer) error {
		_ = stream.SendHeader(nil)
		time.Sleep(time.Second)
		_ = stream.Send(&machinev1alpha1.ConsoleResponse{Stdout: []byte("output")})
		<-stream.Context().Done()
		return nil
	}
	c, err := h.asCell(t, webConsole)
	if err != nil {
		t.Fatal(err)
	}
	var sent atomic.Int64
	go func() {
		for c.Write(make([]byte, 32<<10)) == nil {
			sent.Add(32 << 10)
		}
	}()
	if b, err := c.Read(); err != nil || string(b) != "output" {
		t.Errorf("%q, %v", b, err)
	}
	if n := sent.Load(); n > 2<<20 {
		t.Errorf("%d KiB were taken, and the runtime read none", n>>10)
	}
}

// A computelet that stops ends its sessions.
func TestConsoleEndsWithTheComputelet(t *testing.T) {
	h := startConsoles(t)
	c, err := h.asCell(t, webConsole)
	if err != nil {
		t.Fatal(err)
	}
	h.stop()
	if _, err := c.Read(); err == nil || errors.Is(err, io.EOF) {
		t.Errorf("read %v", err)
	}
	select {
	case <-h.runtime.ended:
	case <-time.After(5 * time.Second):
		t.Error("the session at the runtime stayed")
	}
}

// The certificate on disk counts, so that a renewed one needs no restart.
func TestConsoleTakesTheRenewedCertificate(t *testing.T) {
	dir := t.TempDir()
	write := func(ca *cellpki.CA) {
		crt, key := issued(t)(ca.Hypervisor(testHost))
		for name, b := range map[string][]byte{"ca.crt": ca.PEM, "tls.crt": crt, "tls.key": key} {
			if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	h := startConsoles(t, func(s *consoleServer) {
		s.config = &rest.Config{TLSClientConfig: rest.TLSClientConfig{CAFile: filepath.Join(dir, "ca.crt"), CertFile: filepath.Join(dir, "tls.crt"), KeyFile: filepath.Join(dir, "tls.key")}}
	})
	write(h.ca)
	if _, err := h.asCell(t, webConsole); err != nil {
		t.Fatal(err)
	}
	h.ca = newCA(t)
	if _, err := h.asCell(t, webConsole); err == nil {
		t.Fatal("a CA that the host does not have yet")
	}
	write(h.ca)
	if _, err := h.asCell(t, webConsole); err != nil {
		t.Errorf("after the renewal: %v", err)
	}
}

func TestValidateConsoleAddress(t *testing.T) {
	for a, ok := range map[string]bool{"10.0.0.1:9444": true, "[fd00::1]:9444": true, "0.0.0.0:9444": false, ":9444": false, "10.0.0.1:0": false, "10.0.0.1": false, "host:9444": false} {
		if err := validateConsoleAddress(a); (err == nil) != ok {
			t.Errorf("%s: %v", a, err)
		}
	}
}
