// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package testenv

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

	"github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"

	runtimeac "github.com/ectobase/ectobase/client-go/applyconfigurations/runtime/v1alpha1"
	"github.com/ectobase/ectobase/client-go/clientset/versioned"
	"github.com/ectobase/ectobase/internal/console"
	ginkgo "github.com/ectobase/ectobase/internal/harness"
)

// The Secret with central's certificate for consoles: central of Start and of StartCentral reads
// it (--console-client-secret).
const (
	consoleSecretNamespace = "ectobase-providers"
	consoleSecretName      = "ectobase-central-console"
	consoleSecret          = consoleSecretNamespace + "/" + consoleSecretName
)

// SetConsoleCertificate gives central its certificate for consoles, of the CA that vouches for
// the providers.
func SetConsoleCertificate(ctx context.Context, c client.Client, ca *CA) {
	ginkgo.GinkgoHelper()
	crt, key := must2(ca.CentralConsole())
	gomega.Expect(client.IgnoreAlreadyExists(c.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: consoleSecretNamespace}}))).To(gomega.Succeed())
	s := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: consoleSecretNamespace, Name: consoleSecretName}, Type: corev1.SecretTypeTLS,
		Data: map[string][]byte{corev1.TLSCertKey: crt, corev1.TLSPrivateKeyKey: key}}
	err := c.Create(ctx, s)
	if client.IgnoreAlreadyExists(err) == nil && err != nil {
		err = c.Update(ctx, s)
	}
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
}

// OpenConsole opens the console of resource namespace/name (machines, machineinstances) of the
// group version gv, as cfg.
func OpenConsole(ctx context.Context, cfg *rest.Config, gv, resource, namespace, name, query string) (*console.Conn, error) {
	c, err := console.Dial(ctx, cfg, strings.TrimSuffix(cfg.Host, "/")+"/apis/"+gv+"/namespaces/"+namespace+"/"+resource+"/"+name+"/console"+query)
	if err == nil {
		ginkgo.DeferCleanup(func() { c.Close(nil) })
	}
	return c, err
}

// FreeAddress is an address of this machine with a port that nobody has now.
func FreeAddress() string {
	ginkgo.GinkgoHelper()
	l := must(net.Listen("tcp", "127.0.0.1:0"))
	defer func() { _ = l.Close() }()
	return l.Addr().String()
}

// Echoed expects that the console prints what is typed.
func Echoed(c *console.Conn, text string) {
	ginkgo.GinkgoHelper()
	gomega.Expect(c.Write([]byte(text))).To(gomega.Succeed())
	var got strings.Builder
	for got.Len() < len(text) {
		b, err := c.Read()
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		got.Write(b)
	}
	gomega.Expect(got.String()).To(gomega.Equal(text))
}

// ConsoleEnd returns how the server ends c.
func ConsoleEnd(c *console.Conn) *console.End {
	ginkgo.GinkgoHelper()
	for {
		_, err := c.Read()
		if err == nil {
			continue
		}
		var end *console.End
		gomega.Expect(errors.As(err, &end)).To(gomega.BeTrue(), "%v", err)
		return end
	}
}

// ConsoleHost stands in for the computelet of a host: it echoes at the console of every run.
type ConsoleHost struct {
	// Address is where it serves, for the Host's status.consoleAddress.
	Address string
	// Asked is how often it was asked, and Last is the last request.
	Asked atomic.Int32
	Last  atomic.Pointer[http.Request]

	net.Listener
	mu    sync.Mutex
	conns []net.Conn
}

// ServeConsoles starts a ConsoleHost for c with a certificate. It ends with the spec.
func (c *Cell) ServeConsoles(cert, key []byte) *ConsoleHost {
	ginkgo.GinkgoHelper()
	h := &ConsoleHost{}
	pair, err := tls.X509KeyPair(cert, key)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(c.CA.PEM)
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.Asked.Add(1)
		h.Last.Store(r)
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
	h.Listener, s.Listener = s.Listener, h
	h.Address = h.Addr().String()
	s.StartTLS()
	ginkgo.DeferCleanup(s.Close)
	return h
}

// Accept keeps the connections, so that they can break.
func (h *ConsoleHost) Accept() (net.Conn, error) {
	c, err := h.Listener.Accept()
	if err == nil {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.conns = append(h.conns, c)
	}
	return c, err
}

// BreakOff ends all connections without a word.
func (h *ConsoleHost) BreakOff() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, c := range h.conns {
		_ = c.Close()
	}
}

// SetConsoleAddress reports address on the Host host, as its computelet does. Empty: the host
// has no consoles.
func (c *Cell) SetConsoleAddress(ctx context.Context, host, address string) {
	ginkgo.GinkgoHelper()
	status := runtimeac.HostStatus()
	if address != "" {
		status.WithConsoleAddress(address)
	}
	_, err := versioned.NewForConfigOrDie(c.HostConfig(host)).RuntimeV1alpha1().Hosts().
		ApplyStatus(ctx, runtimeac.Host(host).WithStatus(status), metav1.ApplyOptions{FieldManager: "console-test", Force: true})
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
}
