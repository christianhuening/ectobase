// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package centralcell_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"

	computev1alpha1 "github.com/ectobase/ectobase/api/compute/v1alpha1"
	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	"github.com/ectobase/ectobase/internal/cellpki"
	"github.com/ectobase/ectobase/internal/console"
	"github.com/ectobase/ectobase/internal/testenv"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// The console of a Machine: from kube-apiserver to central, to the API server of a real cell,
// and to a stand-in for the host.
var _ = Describe("the console of a Machine", Ordered, func() {
	const host = "con-a"
	var (
		cell  *testenv.Cell
		admin client.Client
		h     *testenv.ConsoleHost
		// cc is central's record of the cell.
		cc *cellFixture
		vm string
		m  *computev1alpha1.Machine
	)
	asUser := func(name string) *rest.Config {
		cfg := rest.CopyConfig(centralCfg)
		cfg.Impersonate = rest.ImpersonationConfig{UserName: name}
		return cfg
	}
	open := func(ctx context.Context, cfg *rest.Config, ns, name string) (*console.Conn, error) {
		return testenv.OpenConsole(ctx, cfg, "compute.ectobase.dev/v1alpha1", "machines", ns, name, "")
	}
	// refusal is the refusal err of a console.
	refusal := func(err error) *metav1.Status {
		GinkgoHelper()
		var s *apierrors.StatusError
		Expect(errors.As(err, &s)).To(BeTrue(), "%v", err)
		return &s.ErrStatus
	}
	// may gives user the verbs on resources in the namespace, or everywhere.
	may := func(ctx context.Context, user, namespace string, resources []string, verbs ...string) {
		GinkgoHelper()
		meta := metav1.ObjectMeta{Name: uniq("console"), Namespace: namespace}
		rules := []rbacv1.PolicyRule{{APIGroups: []string{"*"}, Resources: resources, Verbs: verbs}}
		subjects := []rbacv1.Subject{{Kind: rbacv1.UserKind, APIGroup: rbacv1.GroupName, Name: user}}
		objs := []client.Object{&rbacv1.Role{ObjectMeta: meta, Rules: rules},
			&rbacv1.RoleBinding{ObjectMeta: meta, RoleRef: rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: meta.Name}, Subjects: subjects}}
		if namespace == "" {
			objs = []client.Object{&rbacv1.ClusterRole{ObjectMeta: meta, Rules: rules},
				&rbacv1.ClusterRoleBinding{ObjectMeta: meta, RoleRef: rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: meta.Name}, Subjects: subjects}}
		}
		for _, o := range objs {
			Expect(central.Create(ctx, o)).To(Succeed())
			DeferCleanup(func(ctx context.Context) { _ = central.Delete(ctx, o) })
		}
	}
	report := func(ctx context.Context, change func(*computev1alpha1.MachineStatus)) {
		GinkgoHelper()
		Eventually(func() error {
			if err := central.Get(ctx, client.ObjectKeyFromObject(m), m); err != nil {
				return err
			}
			change(&m.Status)
			return central.Status().Update(ctx, m)
		}).Should(Succeed())
	}
	endpoint := func(ctx context.Context, server string, ca []byte) {
		GinkgoHelper()
		updateCell(ctx, cc.Name, func(c *computev1alpha1.ComputeCell) {
			c.Status.Endpoint = &computev1alpha1.CellEndpoint{Server: server, CABundle: ca}
		}, true, nil)
	}

	BeforeAll(func(ctx SpecContext) {
		testenv.SetConsoleCertificate(ctx, central, testenv.ProviderCA())
		cell = testenv.StartCell()
		var err error
		admin, err = client.New(cell.AdminConfig(), client.Options{Scheme: testenv.CellScheme()})
		Expect(err).NotTo(HaveOccurred())
		Expect(admin.Create(ctx, &runtimev1alpha1.Host{ObjectMeta: metav1.ObjectMeta{Name: host},
			Spec: runtimev1alpha1.HostSpec{Resources: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("64"), corev1.ResourceMemory: resource.MustParse("64Gi")}}})).To(Succeed())
		cc = newCell(ctx, "console")
		may(ctx, "alice", ns, []string{"machines/console"}, "get", "create")
	})
	BeforeEach(func(ctx SpecContext) {
		crt, key, err := cell.CA.Hypervisor(host)
		Expect(err).NotTo(HaveOccurred())
		h = cell.ServeConsoles(crt, key)
		cell.SetConsoleAddress(ctx, host, h.Address)
		endpoint(ctx, cell.Host, cell.CA.PEM)

		vm = uniq("web")
		m = &computev1alpha1.Machine{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: vm},
			Spec: computev1alpha1.MachineSpec{MachineClassRef: computev1alpha1.LocalObjectReference{Name: "small"},
				Volumes: []computev1alpha1.MachineVolume{{Name: "root", VolumeRef: computev1alpha1.LocalObjectReference{Name: vm}}}}}
		Expect(central.Create(ctx, m)).To(Succeed())
		DeferCleanup(func(ctx context.Context) { _ = central.Delete(ctx, m) })
		inst := &runtimev1alpha1.MachineInstance{ObjectMeta: metav1.ObjectMeta{Namespace: ns},
			Spec: runtimev1alpha1.MachineInstanceSpec{MachineRef: runtimev1alpha1.MachineReference{Name: vm, UID: m.UID}, Class: runtimev1alpha1.InstanceClass{Name: "small"}}}
		Expect(testenv.CreateExecution(ctx, admin, inst)).To(Succeed())
		Expect(testenv.Bind(ctx, admin, inst, host)).To(Succeed())
		report(ctx, func(s *computev1alpha1.MachineStatus) {
			s.Epoch, s.DelegatedUpToEpoch = 1, 1001
			s.ExecutionEpoch, s.Responsible = testenv.ExecutionEpoch, &computev1alpha1.MachineResponsibility{Name: cc.Name}
		})
	})

	It("goes through central and the cell to the host, for longer than a request may take", func(ctx SpecContext) {
		c, err := open(ctx, asUser("alice"), ns, vm)
		Expect(err).NotTo(HaveOccurred())
		testenv.Echoed(c, "\x00\x03\x1b[A\xff\r\n")
		Expect(h.Last.Load().URL.Path).To(Equal("/console/" + ns + "/" + testenv.ExecutionName(vm)))
		time.Sleep(65 * time.Second) // requests end after 60
		testenv.Echoed(c, "still here")
	}, SpecTimeout(3*time.Minute))

	It("opens with the right to create it only, in its namespace only, and for no cell", func(ctx SpecContext) {
		may(ctx, "reader", "", []string{"*"}, "get", "list", "watch")
		may(ctx, "neighbour", "default", []string{"*"}, "*")
		may(ctx, "operator", ns, []string{"machines"}, "*")
		for who, cfg := range map[string]*rest.Config{
			"who may read everything":            asUser("reader"),
			"who may all in another namespace":   asUser("neighbour"),
			"who may do all else to the Machine": asUser("operator"),
			"the cell that has it":               cc.Cfg,
		} {
			_, err := open(ctx, cfg, ns, vm)
			Expect(apierrors.IsForbidden(err)).To(BeTrue(), "%s: %v", who, err)
		}
		Expect(h.Asked.Load()).To(BeZero())
		_, err := open(ctx, asUser("alice"), "default", vm)
		Expect(apierrors.IsForbidden(err)).To(BeTrue(), "%v", err)
	})

	It("says why the VM has no console now", func(ctx SpecContext) {
		_, err := open(ctx, asUser("alice"), ns, "no-such-vm")
		Expect(apierrors.IsNotFound(err)).To(BeTrue(), "%v", err)

		cell.SetConsoleAddress(ctx, host, "")
		_, err = open(ctx, asUser("alice"), ns, vm)
		Expect(refusal(err).Reason).To(BeEquivalentTo(runtimev1alpha1.ConsoleUnsupported))
		Expect(refusal(err).Message).To(ContainSubstring("consoles are off in this cell"))

		By("the run that central knows is not in the cell")
		report(ctx, func(s *computev1alpha1.MachineStatus) { s.ExecutionEpoch++ })
		_, err = open(ctx, asUser("alice"), ns, vm)
		Expect(refusal(err).Reason).To(BeEquivalentTo(runtimev1alpha1.ConsoleNotRunning))

		By("it runs nowhere")
		report(ctx, func(s *computev1alpha1.MachineStatus) {
			s.ExecutionEpoch, s.Responsible = 0, &computev1alpha1.MachineResponsibility{Name: "central"}
			s.Conditions = []metav1.Condition{{Type: computev1alpha1.ConditionHostScheduled, Status: metav1.ConditionFalse, Reason: "Unschedulable", Message: "0 of 3 cells take it", LastTransitionTime: metav1.Now()}}
		})
		_, err = open(ctx, asUser("alice"), ns, vm)
		Expect(refusal(err).Reason).To(BeEquivalentTo(runtimev1alpha1.ConsoleNotRunning))
		Expect(refusal(err).Message).To(ContainSubstring("Unschedulable: 0 of 3 cells take it"))
	})

	It("opens no console of another VM with the same name", func(ctx SpecContext) {
		Expect(central.Delete(ctx, m)).To(Succeed())
		again := &computev1alpha1.Machine{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: vm}, Spec: m.Spec}
		Eventually(func() error { return central.Create(ctx, again) }).Should(Succeed())
		m = again
		report(ctx, func(s *computev1alpha1.MachineStatus) {
			s.Epoch, s.DelegatedUpToEpoch = 1, 1001
			s.ExecutionEpoch, s.Responsible = testenv.ExecutionEpoch, &computev1alpha1.MachineResponsibility{Name: cc.Name}
		})
		_, err := open(ctx, asUser("alice"), ns, vm)
		Expect(refusal(err).Reason).To(BeEquivalentTo(runtimev1alpha1.ConsoleNotRunning))
		Expect(h.Asked.Load()).To(BeZero())
	})

	It("says which part cannot be reached, and not where that is", func(ctx SpecContext) {
		unreachable := func(why string) {
			GinkgoHelper()
			_, err := open(ctx, asUser("alice"), ns, vm)
			s := refusal(err)
			Expect(s.Code).To(BeEquivalentTo(http.StatusServiceUnavailable), "%v", err)
			Expect(s.Reason).To(BeEquivalentTo(runtimev1alpha1.ConsoleUnreachable), "%v", err)
			Expect(s.Message).To(ContainSubstring(why))
			Expect(s.Message).NotTo(ContainSubstring("127.0.0.1"))
		}
		cell.SetConsoleAddress(ctx, host, "127.0.0.1:1")
		unreachable("the host cannot be reached")
		endpoint(ctx, "https://127.0.0.1:1", cell.CA.PEM)
		unreachable("the cell cannot be reached")

		By("another server answers for the cell")
		endpoint(ctx, cell.Host, testenv.NewCA("cell-b").PEM)
		unreachable("the cell cannot be reached")
		endpoint(ctx, cell.Host, cell.CA.PEM)
		cell.SetConsoleAddress(ctx, host, h.Address)

		By("central's certificate is not of the providers' CA, and is then renewed")
		testenv.SetConsoleCertificate(ctx, central, cell.CA)
		unreachable("the cell refuses consoles from here")

		By("it has expired, or is missing, and the cell does not even answer")
		silent, err := net.Listen("tcp", "127.0.0.1:0")
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(silent.Close)
		endpoint(ctx, "https://"+silent.Addr().String(), cell.CA.PEM)
		expired, err := cellpki.NewCA("provider-ca", -time.Minute)
		Expect(err).NotTo(HaveOccurred())
		const invalid = "central's own certificate for the consoles of its cells is not valid"
		began := time.Now()
		testenv.SetConsoleCertificate(ctx, central, &testenv.CA{CA: expired})
		unreachable(invalid)
		Expect(central.Delete(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: "ectobase-providers", Name: "ectobase-central-console"}})).To(Succeed())
		unreachable(invalid)
		Expect(time.Since(began)).To(BeNumerically("<", 5*time.Second))
		endpoint(ctx, cell.Host, cell.CA.PEM)

		testenv.SetConsoleCertificate(ctx, central, testenv.ProviderCA())
		_, err = open(ctx, asUser("alice"), ns, vm)
		Expect(err).NotTo(HaveOccurred())
	})

	It("ends with the reason that central's records give", func(ctx SpecContext) {
		session := func() *console.Conn {
			GinkgoHelper()
			c, err := open(ctx, asUser("alice"), ns, vm)
			Expect(err).NotTo(HaveOccurred())
			testenv.Echoed(c, "here")
			return c
		}
		By("a connection that breaks is no move")
		c := session()
		h.BreakOff()
		Expect(testenv.ConsoleEnd(c).Reason).To(Equal(runtimev1alpha1.ConsoleUnreachable))

		By("the VM runs elsewhere")
		c = session()
		report(ctx, func(s *computev1alpha1.MachineStatus) { s.ExecutionEpoch++ })
		Expect(testenv.ConsoleEnd(c).Reason).To(Equal(runtimev1alpha1.ConsoleMoved))
		report(ctx, func(s *computev1alpha1.MachineStatus) { s.ExecutionEpoch-- })
		c = session()
		report(ctx, func(s *computev1alpha1.MachineStatus) { s.Responsible.Name = "cell-elsewhere" })
		Expect(testenv.ConsoleEnd(c).Reason).To(Equal(runtimev1alpha1.ConsoleMoved))
		report(ctx, func(s *computev1alpha1.MachineStatus) { s.Responsible.Name = cc.Name })

		By("the VM is deleted")
		c = session()
		Expect(central.Delete(ctx, m)).To(Succeed())
		end := testenv.ConsoleEnd(c)
		Expect(end.Reason).To(Equal(runtimev1alpha1.ConsoleDeleted))
		Expect(strings.Contains(end.Message, vm)).To(BeTrue())
	}, SpecTimeout(time.Minute))

	It("has no way to a cell that is shut out of central", func(ctx SpecContext) {
		revoke(ctx, cc.Name)
		_, err := open(ctx, asUser("alice"), ns, vm)
		Expect(refusal(err).Reason).To(BeEquivalentTo(runtimev1alpha1.ConsoleUnreachable))
		Expect(h.Asked.Load()).To(BeZero())
	})
})
