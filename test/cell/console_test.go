// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package cell_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"

	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	runtimeac "github.com/ectobase/ectobase/client-go/applyconfigurations/runtime/v1alpha1"
	"github.com/ectobase/ectobase/internal/cellserver/policy"
	"github.com/ectobase/ectobase/internal/console"
	"github.com/ectobase/ectobase/internal/testenv"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// openConsole opens the console of the run ns/name at the cell, as cfg.
func openConsole(ctx context.Context, cfg *rest.Config, ns, name, query string) (*console.Conn, error) {
	c, err := console.Dial(ctx, cfg, cfg.Host+"/apis/runtime.ectobase.dev/v1alpha1/namespaces/"+ns+"/machineinstances/"+name+"/console"+query)
	if err == nil {
		DeferCleanup(func() { c.Close(nil) })
	}
	return c, err
}

// noConsole expects that err refuses a session with code and reason.
func noConsole(err error, code int32, reason runtimev1alpha1.ConsoleReason) {
	GinkgoHelper()
	var s *apierrors.StatusError
	Expect(errors.As(err, &s)).To(BeTrue(), "%v", err)
	Expect(s.ErrStatus.Code).To(Equal(code), "%v", err)
	Expect(s.ErrStatus.Reason).To(Equal(metav1.StatusReason(reason)), "%v", err)
}

// echoed expects that the console prints what is typed.
func echoed(c *console.Conn, text string) {
	GinkgoHelper()
	Expect(c.Write([]byte(text))).To(Succeed())
	var got strings.Builder
	for got.Len() < len(text) {
		b, err := c.Read()
		Expect(err).NotTo(HaveOccurred())
		got.Write(b)
	}
	Expect(got.String()).To(Equal(text))
}

// consoleEnd returns how the server ends c.
func consoleEnd(c *console.Conn) *console.End {
	GinkgoHelper()
	for {
		_, err := c.Read()
		if err == nil {
			continue
		}
		var end *console.End
		Expect(errors.As(err, &end)).To(BeTrue(), "%v", err)
		return end
	}
}

// consoleHost stands in for the computelet of a host: it echoes at the console of every run,
// has the certificate of cert, and counts who asked.
type consoleHost struct {
	address string
	conns   *conns
	asked   atomic.Int32
	last    atomic.Pointer[http.Request]
}

func serveConsoles(cert, key []byte) *consoleHost {
	GinkgoHelper()
	h := &consoleHost{}
	pair, err := tls.X509KeyPair(cert, key)
	Expect(err).NotTo(HaveOccurred())
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(cell.CA.PEM)
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.asked.Add(1)
		h.last.Store(r)
		c, err := console.Accept(w, r)
		if err != nil {
			return
		}
		defer c.Close(nil)
		for {
			b, err := c.Read()
			if err != nil || c.Write(b) != nil {
				return
			}
		}
	}))
	s.TLS = &tls.Config{Certificates: []tls.Certificate{pair}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: pool}
	h.conns = &conns{Listener: s.Listener}
	s.Listener = h.conns
	s.StartTLS()
	DeferCleanup(s.Close)
	h.address = s.Listener.Addr().String()
	return h
}

// conns keeps the connections of a listener, so that they can break.
type conns struct {
	net.Listener
	mu  sync.Mutex
	all []net.Conn
}

func (c *conns) Accept() (net.Conn, error) {
	conn, err := c.Listener.Accept()
	if err == nil {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.all = append(c.all, conn)
	}
	return conn, err
}

func (c *conns) breakOff() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, conn := range c.all {
		_ = conn.Close()
	}
}

// setConsoleAddress reports address on the Host, as its computelet does.
func setConsoleAddress(ctx context.Context, host, address string) {
	GinkgoHelper()
	status := runtimeac.HostStatus()
	if address != "" {
		status.WithConsoleAddress(address)
	}
	_, err := hostClient(host).RuntimeV1alpha1().Hosts().ApplyStatus(ctx, runtimeac.Host(host).WithStatus(status), metav1.ApplyOptions{FieldManager: "console-test", Force: true})
	Expect(err).NotTo(HaveOccurred())
}

var _ = Describe("the console of a run", func() {
	const host = "console-a"
	var (
		ns   string
		inst *runtimev1alpha1.MachineInstance
		h    *consoleHost
	)
	centralConsole := func() *rest.Config {
		return cell.ConfigOf(testenv.ProviderCA(), policy.GroupCentralConsole, policy.GroupCentralConsole)
	}
	BeforeEach(func(ctx SpecContext) {
		ns = "ecto-" + uuidShort()
		inst = bindInstance(ctx, ns, "web", host)
		h = serveConsoles(func() ([]byte, []byte) {
			c, k, err := cell.CA.Hypervisor(host)
			Expect(err).NotTo(HaveOccurred())
			return c, k
		}())
		setConsoleAddress(ctx, host, h.address)
	})

	It("is a web socket with raw bytes, from the host that the run is bound to", func(ctx SpecContext) {
		for _, cfg := range []*rest.Config{cell.AdminConfig(), centralConsole()} {
			c, err := openConsole(ctx, cfg, ns, inst.Name, "?machineUID="+string(inst.Spec.MachineRef.UID))
			Expect(err).NotTo(HaveOccurred())
			echoed(c, "\x00\x03\x1b[A\xff\r\n")
			r := h.last.Load()
			Expect(r.URL.Path).To(Equal("/console/" + ns + "/" + inst.Name))
			Expect(r.URL.Query().Get("uid")).To(Equal(string(inst.UID)))
			Expect(r.TLS.PeerCertificates[0].Subject.CommonName).To(Equal(console.ServerName), "the cell-apiserver's own identity, and not the caller's")
			Expect(r.TLS.PeerCertificates[0].Subject.Organization).To(BeEmpty())
		}
	})

	It("opens for nobody who only reads, and for no host, provider or controller", func(ctx SpecContext) {
		for who, cfg := range map[string]*rest.Config{
			"a cell viewer, who may get everything": cell.Config("prometheus", policy.GroupCellViewers),
			"somebody without a group":              cell.Config("bob"),
			"the host that has it":                  cell.HostConfig(host),
			"another host":                          cell.HostConfig("console-b"),
			"a volume provider":                     cell.ProviderConfig("volumepool/ssd"),
			"a network provider":                    cell.ProviderConfig("evpn"),
			"the cell agent":                        cell.CellAgentConfig(),
			"the cell scheduler":                    cell.SchedulerConfig(),
		} {
			_, err := openConsole(ctx, cfg, ns, inst.Name, "")
			Expect(apierrors.IsForbidden(err)).To(BeTrue(), "%s: %v", who, err)
		}
		Expect(h.asked.Load()).To(BeZero(), "a refused request reached the host")
	})

	It("knows central's console by a certificate of the providers' CA only, which opens consoles and nothing else", func(ctx SpecContext) {
		_, err := openConsole(ctx, cell.Config(policy.GroupCentralConsole, policy.GroupCentralConsole), ns, inst.Name, "")
		Expect(apierrors.IsUnauthorized(err)).To(BeTrue(), "of the cell's own CA: %v", err)
		_, err = openConsole(ctx, cell.ConfigOf(testenv.NewCA("provider-ca"), policy.GroupCentralConsole, policy.GroupCentralConsole), ns, inst.Name, "")
		Expect(apierrors.IsUnauthorized(err)).To(BeTrue(), "of a stranger's CA: %v", err)
		for _, path := range []string{"/namespaces/" + ns + "/machineinstances/" + inst.Name, "/namespaces/" + ns + "/machineinstances", "/hosts", "/volumeattachments"} {
			code, err := testenv.HTTPStatus(centralConsole(), http.MethodGet, "/apis/runtime.ectobase.dev/v1alpha1"+path)
			Expect(err).NotTo(HaveOccurred())
			Expect(code).To(Equal(http.StatusForbidden), path)
		}
		Expect(h.asked.Load()).To(BeZero())
	})

	It("does not let the API server's own certificate in as a client", func() {
		crt, key, err := cell.CA.Serving(nil, nil)
		Expect(err).NotTo(HaveOccurred())
		Expect(answer(&rest.Config{Host: cell.Host, TLSClientConfig: rest.TLSClientConfig{CAData: cell.CA.PEM, CertData: crt, KeyData: key}})).To(Equal(http.StatusUnauthorized))
	})

	It("is found in its namespace only, and only for the VM that central means", func(ctx SpecContext) {
		_, err := openConsole(ctx, cell.AdminConfig(), "ecto-"+uuidShort(), inst.Name, "")
		Expect(apierrors.IsNotFound(err)).To(BeTrue(), "%v", err)
		_, err = openConsole(ctx, centralConsole(), ns, inst.Name, "?machineUID=another")
		noConsole(err, http.StatusConflict, runtimev1alpha1.ConsoleNotRunning)
		Expect(h.asked.Load()).To(BeZero())
	})

	It("is refused with the reason while the run is on no host, or its host has no consoles", func(ctx SpecContext) {
		unbound := bindInstance(ctx, ns, "waits", "")
		_, err := openConsole(ctx, cell.AdminConfig(), ns, unbound.Name, "")
		noConsole(err, http.StatusConflict, runtimev1alpha1.ConsoleNotRunning)
		setConsoleAddress(ctx, host, "")
		_, err = openConsole(ctx, cell.AdminConfig(), ns, inst.Name, "")
		noConsole(err, http.StatusUnprocessableEntity, runtimev1alpha1.ConsoleUnsupported)
	})

	It("takes no other host at the address of this one", func(ctx SpecContext) {
		stranger := testenv.NewCA("cell-a")
		hypervisor := func(ca *testenv.CA, name string) *consoleHost {
			crt, key, err := ca.Hypervisor(name)
			Expect(err).NotTo(HaveOccurred())
			return serveConsoles(crt, key)
		}
		client, clientKey := cell.CA.ClientCert(policy.HypervisorPrefix+host, policy.GroupHypervisors)
		server, serverKey, err := cell.CA.Serving(nil, nil)
		Expect(err).NotTo(HaveOccurred())
		for who, other := range map[string]*consoleHost{
			"another host of the cell":                            hypervisor(cell.CA, "console-b"),
			"a host of this name of another CA":                   hypervisor(stranger, host),
			"the host's certificate without the usage \"server\"": serveConsoles(client, clientKey),
			"the API server itself":                               serveConsoles(server, serverKey),
		} {
			setConsoleAddress(ctx, host, other.address)
			_, err := openConsole(ctx, cell.AdminConfig(), ns, inst.Name, "")
			noConsole(err, http.StatusServiceUnavailable, runtimev1alpha1.ConsoleUnreachable)
			Expect(err.Error()).To(ContainSubstring("the host cannot be reached"), who)
			Expect(err.Error()).NotTo(ContainSubstring("127.0.0.1"), "an address is not for the user")
			Expect(other.asked.Load()).To(BeZero(), who)
		}
	})

	It("takes no host whose certificate is retired", func(ctx SpecContext) {
		crt, key, err := cell.CA.Hypervisor(host)
		Expect(err).NotTo(HaveOccurred())
		old := serveConsoles(crt, key)
		setConsoleAddress(ctx, host, old.address)
		_, err = openConsole(ctx, cell.AdminConfig(), ns, inst.Name, "")
		Expect(err).NotTo(HaveOccurred())
		Expect(admin.Create(ctx, &runtimev1alpha1.RevokedHostCredential{ObjectMeta: metav1.ObjectMeta{Name: fingerprintOf(&rest.Config{TLSClientConfig: rest.TLSClientConfig{CertData: crt}})},
			Spec: runtimev1alpha1.RevokedHostCredentialSpec{Host: host, RevokedAt: metav1.Now(), Reason: "test", NotAfter: metav1.NewTime(time.Now().Add(time.Hour))}})).To(Succeed())
		Eventually(func() error {
			_, err := openConsole(ctx, cell.AdminConfig(), ns, inst.Name, "")
			return err
		}).Should(MatchError(ContainSubstring("the host cannot be reached")))
	})

	It("ends with Moved once the run is over, although its host says nothing", func(ctx SpecContext) {
		c, err := openConsole(ctx, cell.AdminConfig(), ns, inst.Name, "")
		Expect(err).NotTo(HaveOccurred())
		echoed(c, "here")
		Expect(admin.Delete(ctx, inst)).To(Succeed())
		Expect(consoleEnd(c).Reason).To(Equal(runtimev1alpha1.ConsoleMoved))
	}, SpecTimeout(30*time.Second))

	It("ends with Unreachable when the host is gone, and not with a guess", func(ctx SpecContext) {
		crt, key, err := cell.CA.Hypervisor(host)
		Expect(err).NotTo(HaveOccurred())
		gone := serveConsoles(crt, key)
		setConsoleAddress(ctx, host, gone.address)
		c, err := openConsole(ctx, cell.AdminConfig(), ns, inst.Name, "")
		Expect(err).NotTo(HaveOccurred())
		echoed(c, "here")
		gone.conns.breakOff()
		Expect(consoleEnd(c).Reason).To(Equal(runtimev1alpha1.ConsoleUnreachable))
	})
})
