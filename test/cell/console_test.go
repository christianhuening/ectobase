// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package cell_test

import (
	"context"
	"errors"
	"net/http"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"

	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	"github.com/ectobase/ectobase/internal/cellserver/policy"
	"github.com/ectobase/ectobase/internal/console"
	"github.com/ectobase/ectobase/internal/testenv"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// openConsole opens the console of the run ns/name at the cell, as cfg.
func openConsole(ctx context.Context, cfg *rest.Config, ns, name, query string) (*console.Conn, error) {
	return testenv.OpenConsole(ctx, cfg, "runtime.ectobase.dev/v1alpha1", "machineinstances", ns, name, query)
}

// noConsole expects that err refuses a session with code and reason.
func noConsole(err error, code int32, reason runtimev1alpha1.ConsoleReason) {
	GinkgoHelper()
	var s *apierrors.StatusError
	Expect(errors.As(err, &s)).To(BeTrue(), "%v", err)
	Expect(s.ErrStatus.Code).To(Equal(code), "%v", err)
	Expect(s.ErrStatus.Reason).To(Equal(metav1.StatusReason(reason)), "%v", err)
}

var _ = Describe("the console of a run", func() {
	const host = "console-a"
	var (
		ns   string
		inst *runtimev1alpha1.MachineInstance
		h    *testenv.ConsoleHost
	)
	centralConsole := func() *rest.Config {
		return cell.ConfigOf(testenv.ProviderCA(), policy.GroupCentralConsole, policy.GroupCentralConsole)
	}
	BeforeEach(func(ctx SpecContext) {
		ns = "ecto-" + uuidShort()
		inst = bindInstance(ctx, ns, "web", host)
		h = cell.ServeConsoles(func() ([]byte, []byte) {
			c, k, err := cell.CA.Hypervisor(host)
			Expect(err).NotTo(HaveOccurred())
			return c, k
		}())
		cell.SetConsoleAddress(ctx, host, h.Address)
	})

	It("is a web socket with raw bytes, from the host that the run is bound to", func(ctx SpecContext) {
		for _, cfg := range []*rest.Config{cell.AdminConfig(), centralConsole()} {
			c, err := openConsole(ctx, cfg, ns, inst.Name, "?machineUID="+string(inst.Spec.MachineRef.UID))
			Expect(err).NotTo(HaveOccurred())
			testenv.Echoed(c, "\x00\x03\x1b[A\xff\r\n")
			r := h.Last.Load()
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
		Expect(h.Asked.Load()).To(BeZero(), "a refused request reached the host")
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
		Expect(h.Asked.Load()).To(BeZero())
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
		Expect(h.Asked.Load()).To(BeZero())
	})

	It("is refused with the reason while the run is on no host, or its host has no consoles", func(ctx SpecContext) {
		unbound := bindInstance(ctx, ns, "waits", "")
		_, err := openConsole(ctx, cell.AdminConfig(), ns, unbound.Name, "")
		noConsole(err, http.StatusConflict, runtimev1alpha1.ConsoleNotRunning)
		cell.SetConsoleAddress(ctx, host, "")
		_, err = openConsole(ctx, cell.AdminConfig(), ns, inst.Name, "")
		noConsole(err, http.StatusUnprocessableEntity, runtimev1alpha1.ConsoleUnsupported)
		Expect(err.Error()).To(ContainSubstring("consoles are off in this cell"))
	})

	It("takes no other host at the address of this one", func(ctx SpecContext) {
		stranger := testenv.NewCA("cell-a")
		hypervisor := func(ca *testenv.CA, name string) *testenv.ConsoleHost {
			crt, key, err := ca.Hypervisor(name)
			Expect(err).NotTo(HaveOccurred())
			return cell.ServeConsoles(crt, key)
		}
		client, clientKey := cell.CA.ClientCert(policy.HypervisorPrefix+host, policy.GroupHypervisors)
		server, serverKey, err := cell.CA.Serving(nil, nil)
		Expect(err).NotTo(HaveOccurred())
		for who, other := range map[string]*testenv.ConsoleHost{
			"another host of the cell":                            hypervisor(cell.CA, "console-b"),
			"a host of this name of another CA":                   hypervisor(stranger, host),
			"the host's certificate without the usage \"server\"": cell.ServeConsoles(client, clientKey),
			"the API server itself":                               cell.ServeConsoles(server, serverKey),
		} {
			cell.SetConsoleAddress(ctx, host, other.Address)
			_, err := openConsole(ctx, cell.AdminConfig(), ns, inst.Name, "")
			noConsole(err, http.StatusServiceUnavailable, runtimev1alpha1.ConsoleUnreachable)
			Expect(err.Error()).To(ContainSubstring("the host cannot be reached"), who)
			Expect(err.Error()).NotTo(ContainSubstring("127.0.0.1"), "an address is not for the user")
			Expect(other.Asked.Load()).To(BeZero(), who)
		}
	})

	It("takes no host whose certificate is retired", func(ctx SpecContext) {
		crt, key, err := cell.CA.Hypervisor(host)
		Expect(err).NotTo(HaveOccurred())
		old := cell.ServeConsoles(crt, key)
		cell.SetConsoleAddress(ctx, host, old.Address)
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
		testenv.Echoed(c, "here")
		Expect(admin.Delete(ctx, inst)).To(Succeed())
		Expect(testenv.ConsoleEnd(c).Reason).To(Equal(runtimev1alpha1.ConsoleMoved))
	}, SpecTimeout(30*time.Second))

	It("ends with Unreachable when the host is gone, and not with a guess", func(ctx SpecContext) {
		crt, key, err := cell.CA.Hypervisor(host)
		Expect(err).NotTo(HaveOccurred())
		gone := cell.ServeConsoles(crt, key)
		cell.SetConsoleAddress(ctx, host, gone.Address)
		c, err := openConsole(ctx, cell.AdminConfig(), ns, inst.Name, "")
		Expect(err).NotTo(HaveOccurred())
		testenv.Echoed(c, "here")
		gone.BreakOff()
		Expect(testenv.ConsoleEnd(c).Reason).To(Equal(runtimev1alpha1.ConsoleUnreachable))
	})
})
