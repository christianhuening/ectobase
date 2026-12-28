// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package computelet

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	"github.com/ectobase/ectobase/eri/eristatus"
	machinev1alpha1 "github.com/ectobase/ectobase/eri/gen/ectobase/eri/machine/v1alpha1"
	"github.com/ectobase/ectobase/internal/console"
)

// consoleServer serves the serial consoles of this host's VMs, and nothing else, to the
// cell's API server, and to nobody else. It shows itself with the certificate that the
// computelet has as a client of the cell, and takes one of the same CA with the API server's
// name. It checks no user: the API server did.
type consoleServer struct {
	host, address string
	// config is that of the computelet's client. Its files are read anew for each connection,
	// so that a renewed certificate is taken.
	config *rest.Config
	// reader has the instances of this host only.
	reader   client.Reader
	machines machinev1alpha1.MachineRuntimeClient
	// openTimeout is how long the machine runtime may take to open a console.
	openTimeout time.Duration
}

// validateConsoleAddress checks an address that the API server of the cell is to call.
func validateConsoleAddress(a string) error {
	if ap, err := netip.ParseAddrPort(a); err != nil || ap.Port() == 0 || ap.Addr().IsUnspecified() {
		return fmt.Errorf("computelet options: ConsoleAddress %q must be IP:PORT, an address of the host and not of all its interfaces", a)
	}
	return nil
}

// Start serves until ctx is done. Without its port the host has no consoles, and does all
// else, so it is only tried again.
func (s *consoleServer) Start(ctx context.Context) error {
	log := ctrl.LoggerFrom(ctx).WithName("console")
	server := &http.Server{Handler: s.handler(), ReadHeaderTimeout: 10 * time.Second,
		BaseContext: func(net.Listener) context.Context { return ctx }}
	defer context.AfterFunc(ctx, func() { _ = server.Close() })()
	for ctx.Err() == nil {
		l, err := net.Listen("tcp", s.address)
		if err == nil {
			err = server.Serve(tls.NewListener(l, &tls.Config{MinVersion: tls.VersionTLS13, GetConfigForClient: s.tlsConfig}))
		}
		if ctx.Err() == nil {
			log.Error(err, "serving the consoles, trying again", "address", s.address)
			select {
			case <-ctx.Done():
			case <-time.After(5 * time.Second):
			}
		}
	}
	return nil
}

func (s *consoleServer) tlsConfig(*tls.ClientHelloInfo) (*tls.Config, error) {
	cfg := rest.CopyConfig(s.config)
	if err := rest.LoadTLSFiles(cfg); err != nil {
		return nil, err
	}
	pair, err := tls.X509KeyPair(cfg.CertData, cfg.KeyData)
	if err != nil {
		return nil, err
	}
	ca := x509.NewCertPool()
	if !ca.AppendCertsFromPEM(cfg.CAData) {
		return nil, errors.New("the kubeconfig has no CA of the cell")
	}
	return &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{pair}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: ca}, nil
}

func (s *consoleServer) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+console.Path("{namespace}", "{name}"), func(w http.ResponseWriter, r *http.Request) {
		log := ctrl.LoggerFrom(r.Context()).WithName("console").WithValues("instance", r.PathValue("namespace")+"/"+r.PathValue("name"))
		if err := admitCaller(r); err != nil {
			log.Info("a console was refused", "from", r.RemoteAddr, "why", err.Error())
			console.WriteRefusal(w, err)
			return
		}
		vm, err := s.open(r)
		if err != nil {
			log.Info("a console was refused", "why", err.Error(), "cause", errors.Unwrap(err))
			console.WriteRefusal(w, err)
			return
		}
		user, err := console.Accept(w, r)
		if err != nil {
			vm.Close(nil)
			return
		}
		if end := console.Relay(r.Context(), user, vm, time.Hour, nil); end != nil && end.Cause != nil {
			log.Info("a console ended", "how", end.Error(), "cause", end.Cause)
		}
	})
	return mux
}

// admitCaller refuses everybody but the API server of the cell. That the cell's CA signed the
// certificate was checked when the connection was made.
func admitCaller(r *http.Request) error {
	if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
		return apierrors.NewUnauthorized("no certificate")
	}
	if got := r.TLS.PeerCertificates[0].Subject; got.CommonName != console.ServerName || len(got.Organization) > 0 {
		return apierrors.NewForbidden(runtimev1alpha1.SchemeGroupVersion.WithResource("machineinstances/console").GroupResource(), r.PathValue("name"),
			fmt.Errorf("a host takes consoles from a certificate with the name %q and no organization, and this one is of %q, organization %q", console.ServerName, got.CommonName, got.Organization))
	}
	return nil
}

// open opens the console of the instance that r names, at the machine runtime.
func (s *consoleServer) open(r *http.Request) (console.Side, error) {
	// Before anything is opened: a session takes the console over from another one.
	if !websocket.IsWebSocketUpgrade(r) {
		return nil, apierrors.NewBadRequest("a console is a web socket")
	}
	inst := &runtimev1alpha1.MachineInstance{}
	err := s.reader.Get(r.Context(), client.ObjectKey{Namespace: r.PathValue("namespace"), Name: r.PathValue("name")}, inst)
	if client.IgnoreNotFound(err) != nil {
		return nil, err
	}
	if err != nil || string(inst.UID) != r.URL.Query().Get(console.InstanceUID) || inst.Spec.HostRef == nil || inst.Spec.HostRef.Name != s.host {
		return nil, console.Ended(runtimev1alpha1.ConsoleNotRunning, "the host does not have the VM")
	}
	ref, err := MachineRef(inst)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(r.Context())
	late := time.AfterFunc(s.openTimeout, cancel)
	stream, err := s.machines.Console(ctx)
	if err == nil {
		// An error of Send says nothing: the runtime's is what Recv returns.
		_ = stream.Send(&machinev1alpha1.ConsoleRequest{Input: &machinev1alpha1.ConsoleRequest_Start{Start: &machinev1alpha1.ConsoleStart{Ref: ref}}})
		header, herr := stream.Header()
		if err = herr; err == nil && header == nil { // a call that ended without headers was refused
			_, err = stream.Recv()
		}
	}
	if !late.Stop() && err == nil {
		err = context.DeadlineExceeded
	}
	if err != nil {
		cancel()
		end := consoleEnd(err)
		if status.Code(err) == codes.NotFound {
			end.Reason = runtimev1alpha1.ConsoleNotRunning
		}
		return nil, end
	}
	return &runtimeConsole{stream: stream, cancel: cancel, gone: make(chan struct{})}, nil
}

// runtimeConsole is the machine runtime's side of a session.
type runtimeConsole struct {
	stream machinev1alpha1.MachineRuntime_ConsoleClient
	cancel context.CancelFunc
	gone   chan struct{} // closed when Read ended
	once   sync.Once
	send   sync.Mutex
}

func (c *runtimeConsole) Read() ([]byte, error) {
	for {
		m, err := c.stream.Recv()
		if err != nil {
			c.once.Do(func() { close(c.gone) })
			return nil, consoleEnd(err)
		}
		if b := m.GetStdout(); len(b) > 0 {
			return b, nil
		}
	}
}

func (c *runtimeConsole) Write(b []byte) error {
	c.send.Lock()
	defer c.send.Unlock()
	return c.stream.Send(&machinev1alpha1.ConsoleRequest{Input: &machinev1alpha1.ConsoleRequest_Stdin{Stdin: b}})
}

// Close lets the runtime take what was typed before: to cancel the call would drop it. A
// Write that still waits means that the VM takes nothing.
func (c *runtimeConsole) Close(*console.End) {
	defer c.cancel()
	if !c.send.TryLock() {
		return
	}
	_ = c.stream.CloseSend()
	c.send.Unlock()
	select {
	case <-c.gone:
	case <-time.After(time.Second):
	}
}

// consoleEnd is what the end of the runtime's session, err, means to the user. Whether the VM
// is deleted or moved is for the records to say if the runtime only does not have it.
func consoleEnd(err error) *console.End {
	end := console.Ended(runtimev1alpha1.ConsoleUnreachable, "the machine runtime of the host ended the session")
	switch {
	case eristatus.Reason(err) == eristatus.ReasonConsoleTakenOver:
		end = console.Ended(runtimev1alpha1.ConsoleTakenOver, "another session has the console now")
	case eristatus.Reason(err) == eristatus.ReasonStaleEpoch:
		end = console.Ended(runtimev1alpha1.ConsoleMoved, "this run of the VM is over")
	case status.Code(err) == codes.NotFound:
		end.Message = "the host does not have the VM"
	case status.Code(err) == codes.FailedPrecondition:
		end = console.Ended(runtimev1alpha1.ConsoleNotRunning, "the VM does not run at the host yet")
	case status.Code(err) == codes.Unimplemented:
		end = console.Ended(runtimev1alpha1.ConsoleUnsupported, "the machine runtime of the host has no console")
	case status.Code(err) == codes.Unavailable:
		end.Message = "the machine runtime of the host cannot be reached"
	}
	end.Cause = err
	return end
}
