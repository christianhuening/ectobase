// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package cell_test

import (
	"context"
	"net"
	"syscall"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"

	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	"github.com/ectobase/ectobase/eri/fake"
	"github.com/ectobase/ectobase/internal/console"
	"github.com/ectobase/ectobase/internal/testenv"
	"github.com/ectobase/ectobase/pkg/computelet"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// The computelet a contended spec runs (B7.4c.2): stopped and started
// again at an observed state, its journal's writes failing, and crashed
// at a named point of its journal, on a cell of its own with a cell
// scheduler.
var _ = Describe("a computelet the contended specs run", Ordered, func() {
	const host = "te-computelet"
	var (
		cc    *testenv.Cell
		c     client.Client
		vms   *machines
		opts  computelet.Options
		rt    *fake.MachineRuntime
		first *testenv.Computelet
	)
	BeforeAll(func() {
		cc = testenv.StartCell()
		cc.Identify(context.Background()) // no cell agent does it
		var err error
		c, err = client.New(cc.AdminConfig(), client.Options{Scheme: testenv.CellScheme()})
		Expect(err).NotTo(HaveOccurred())
		vms = runMachines(cc.AdminConfig())
		s := testenv.RunCellScheduler(cc, testenv.CellScheme(), testenv.CellProcessOptions{})
		DeferCleanup(s.Stop)
		rt = fake.NewMachineRuntime()
		opts = computelet.Options{
			HostName:         host,
			Resources:        corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("2"), corev1.ResourceMemory: resource.MustParse("2Gi")},
			Config:           cc.HostConfig(host, net.ParseIP("10.250.0.1")),
			StorageAddresses: []string{"10.250.0.1"},
			Plugins:          []computelet.PluginEndpoint{{Endpoint: "volumes", Conn: fake.Serve(GinkgoT(), fake.NewVolumePlugin().Register)}},
			JournalDir:       testenv.NewJournalDir(),
			ResyncInterval:   time.Second,
			LeaseDuration:    8 * time.Second,
			ConsoleAddress:   testenv.FreeAddress(),
		}
	})

	// run runs a computelet with opts, on a connection of its own to the
	// host's runtime, as a process started again dials its providers anew.
	run := func(faults *testenv.JournalFaults) *testenv.Computelet {
		o := opts
		o.MachineRuntime = fake.Serve(GinkgoT(), rt.Register)
		return testenv.RunComputelet(o, faults)
	}
	record := func(ctx context.Context, g Gomega) *runtimev1alpha1.HostAllocation {
		rec := &runtimev1alpha1.HostAllocation{}
		g.Expect(c.Get(ctx, client.ObjectKey{Name: host}, rec)).To(Succeed())
		return rec
	}

	It("runs a computelet that stops and starts again as a new session", func(ctx SpecContext) {
		first = run(nil)
		Eventually(func(g Gomega) {
			g.Expect(record(ctx, g).Spec.Quarantine).To(BeNil(), "the inventory cleared the new host's record")
		}).WithTimeout(time.Minute).Should(Succeed())
		session := func(g Gomega) string {
			h := &runtimev1alpha1.Host{}
			g.Expect(c.Get(ctx, client.ObjectKey{Name: host}, h)).To(Succeed())
			g.Expect(h.Status.Inventory).NotTo(BeNil())
			return h.Status.Inventory.SessionUID
		}
		was := session(Default)
		first.Stop()
		Expect(first.Exited()).To(BeClosed())
		Expect(first.Err()).To(Succeed())
		again := run(nil)
		Eventually(session).ShouldNot(Equal(was), "a new session reports")
		again.Stop()
	})

	It("makes no gated call while its journal cannot be written, and makes it once it can", func(ctx SpecContext) {
		faults := &testenv.JournalFaults{}
		faults.FailWrites(syscall.ENOSPC)
		p := run(faults)
		vms.create(ctx, vm{ns: "default", name: "full", class: "one"})
		Eventually(faults.Refused).WithTimeout(time.Minute).Should(BeNumerically(">", 0), "an intent was refused")
		Expect(p.Calls()).NotTo(ContainElement("CreateMachine "+vms.id("full")), "the call is not made without its intent")
		faults.FailWrites(nil)
		Eventually(p.Called).WithArguments("CreateMachine " + vms.id("full")).WithTimeout(time.Minute).Should(BeTrue())
		p.Stop()
	})

	It("crashes at a named point of its journal: the intent stays, the call is not made, and the next session reads it back Uncertain", func(ctx SpecContext) {
		faults := &testenv.JournalFaults{}
		p := run(faults)
		vms.create(ctx, vm{ns: "default", name: "crash", class: "one", before: func(id string) {
			faults.CrashAt(computelet.JournalFaultIntentRecorded, computelet.JournalCreateMachine, id)
		}})
		id := vms.id("crash")
		Eventually(p.Exited()).WithTimeout(time.Minute).Should(BeClosed())
		Expect(faults.Crashed()).To(BeTrue())
		Expect(p.Killed()).To(BeTrue())
		Expect(p.Calls()).NotTo(ContainElement("CreateMachine "+id), "the crashed process made no call after the intent")

		By("the next session reports the create unresolved while its own repeat of it is held")
		release := rt.HoldCall("CreateMachine", id)
		DeferCleanup(release)
		next := run(nil)
		DeferCleanup(next.Stop)
		Eventually(func(g Gomega) {
			h := &runtimev1alpha1.Host{}
			g.Expect(c.Get(ctx, client.ObjectKey{Name: host}, h)).To(Succeed())
			g.Expect(h.Status.Inventory).NotTo(BeNil())
			g.Expect(h.Status.Inventory.UnresolvedOperations).To(ContainElement(And(HaveField("Op", "CreateMachine"), HaveField("Target", ContainSubstring(id)))))
		}).WithTimeout(time.Minute).Should(Succeed())

		By("released, the machine is listed: the create resolves as present")
		release()
		Eventually(func(g Gomega) {
			h := &runtimev1alpha1.Host{}
			g.Expect(c.Get(ctx, client.ObjectKey{Name: host}, h)).To(Succeed())
			g.Expect(h.Status.Inventory.UnresolvedOperations).To(BeEmpty())
			g.Expect(h.Status.Inventory.Explained).To(Equal(h.Status.Inventory.Machines))
		}).WithTimeout(time.Minute).Should(Succeed())
	})

	It("serves the console of its VMs to the cell-apiserver, and to nobody else", func(ctx SpecContext) {
		p := run(nil)
		DeferCleanup(p.Stop)
		inst := vms.create(ctx, vm{ns: "default", name: "console", class: "one"})
		var con *console.Conn
		Eventually(func() (err error) {
			con, err = openConsole(ctx, cc.AdminConfig(), inst.Namespace, inst.Name, "")
			return err
		}).WithTimeout(time.Minute).Should(Succeed(), "refused while the VM is on no host, or its host has not created it")
		testenv.Echoed(con, "\x00\x03hello\r")
		h := &runtimev1alpha1.Host{}
		Expect(c.Get(ctx, client.ObjectKey{Name: host}, h)).To(Succeed())
		Expect(h.Status.ConsoleAddress).To(Equal(opts.ConsoleAddress))

		By("a cell admin who calls the host itself is refused")
		admin := rest.CopyConfig(cc.AdminConfig())
		admin.TLSClientConfig = rest.TLSClientConfig{Insecure: true, CertData: admin.CertData, KeyData: admin.KeyData}
		_, err := console.Dial(ctx, admin, "https://"+opts.ConsoleAddress+console.Path(inst.Namespace, inst.Name)+"?uid="+string(inst.UID))
		Expect(apierrors.IsForbidden(err)).To(BeTrue(), "%v", err)
		Expect(err.Error()).To(ContainSubstring(console.ServerName))

		By("a second session takes over, and nothing that the first one types arrives after that")
		first := con
		con, err = openConsole(ctx, cc.AdminConfig(), inst.Namespace, inst.Name, "")
		Expect(err).NotTo(HaveOccurred())
		_ = first.Write([]byte("too late"))
		end := testenv.ConsoleEnd(first)
		Expect(end.Reason).To(Equal(runtimev1alpha1.ConsoleTakenOver), "%v", end)
		testenv.Echoed(con, "mine")

		By("the session stays while the VM is switched off and on")
		power := func(p runtimev1alpha1.Power) {
			GinkgoHelper()
			Eventually(func() error {
				if err := c.Get(ctx, client.ObjectKeyFromObject(inst), inst); err != nil {
					return err
				}
				inst.Spec.Power = p
				return c.Update(ctx, inst)
			}).Should(Succeed())
		}
		power(runtimev1alpha1.PowerOff)
		Eventually(p.Called).WithArguments("UpdatePower " + vms.id("console")).WithTimeout(time.Minute).Should(BeTrue())
		power(runtimev1alpha1.PowerOn)
		Eventually(func() (string, error) {
			err := c.Get(ctx, client.ObjectKeyFromObject(inst), inst)
			return string(inst.Status.State), err
		}).WithTimeout(time.Minute).Should(Equal("Running"))
		testenv.Echoed(con, "still here")

		By("and ends with the run")
		vms.forget(ctx, inst)
		Expect(testenv.ConsoleEnd(con).Reason).To(Equal(runtimev1alpha1.ConsoleMoved))
	})
})
