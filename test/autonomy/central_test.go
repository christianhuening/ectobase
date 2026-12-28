// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package autonomy_test

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/onsi/gomega/gexec"
	clientv3 "go.etcd.io/etcd/client/v3"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"go.opendefense.cloud/kit/envtest"

	computev1alpha1 "github.com/ectobase/ectobase/api/compute/v1alpha1"
	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	"github.com/ectobase/ectobase/internal/testenv"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// centralPlane is central as three processes: a kube-apiserver, the
// ectobase-apiserver it aggregates, and ectobase-controller-manager with every
// central controller. stop ends all three and start runs them again, on the
// same ports and certificates, as after an outage.
//
// Their etcd runs on. It is the witness of an outage: whatever had reached
// central would be in it.
type centralPlane struct {
	client.Client
	cfg *rest.Config

	api         *testenv.Central
	controllers *envtest.Process
	// manager is the program of ectobase-controller-manager.
	manager    string
	kubeconfig string

	etcd *clientv3.Client
	// writes are the keys written to central's etcd since it was stopped;
	// ending seen closes it.
	writes chan string
	seen   context.CancelFunc
}

// startCentral starts central until the suite ends.
func startCentral() *centralPlane {
	GinkgoHelper()
	c := &centralPlane{}
	var err error
	c.manager, err = gexec.Build("github.com/ectobase/ectobase/cmd/ectobase-controller-manager")
	Expect(err).NotTo(HaveOccurred())
	c.api = testenv.StartCentral(testenv.Scheme())
	c.Client, c.cfg = c.api.Client, c.api.Config
	DeferCleanup(c.stopControllers)
	c.kubeconfig = testenv.WriteKubeconfig(c.cfg)
	c.etcd, err = clientv3.New(clientv3.Config{Endpoints: []string{c.api.EtcdURL()}, DialTimeout: 10 * time.Second})
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(c.etcd.Close)
	return c
}

// startControllers runs ectobase-controller-manager with short timings.
func (c *centralPlane) startControllers() {
	GinkgoHelper()
	cmd := exec.Command(c.manager,
		"--leader-elect=false", "--metrics-bind-address=0", "--health-probe-bind-address=0",
		"--cell-lease-duration-max="+cellLease.String(), "--cell-grace="+cellGrace.String(),
		"--cell-health-deadline=10s", "--advance-backoff=2s", "--max-advance-backoff=10s")
	cmd.Env = append(os.Environ(), "KUBECONFIG="+c.kubeconfig)
	var err error
	c.controllers, err = envtest.StartProcess(cmd, GinkgoWriter)
	Expect(err).NotTo(HaveOccurred())
}

func (c *centralPlane) stopControllers() {
	if c.controllers != nil {
		_ = c.controllers.Stop(5 * time.Second) // the error says that it was killed
	}
}

// stop ends central's three processes, and has its etcd report every key that
// is written from then on.
func (c *centralPlane) stop(ctx context.Context) {
	GinkgoHelper()
	c.stopControllers()
	c.api.Stop()
	Expect(c.up()).To(BeFalse())

	resp, err := c.etcd.Get(ctx, "/", clientv3.WithLimit(1))
	Expect(err).NotTo(HaveOccurred())
	watched, cancel := context.WithCancel(context.Background())
	c.writes, c.seen = make(chan string, 1000), cancel
	changes := c.etcd.Watch(watched, "", clientv3.WithPrefix(), clientv3.WithRev(resp.Header.Revision+1))
	go func() {
		defer close(c.writes)
		for r := range changes {
			if r.Err() != nil && watched.Err() == nil {
				c.writes <- "the watch of central's etcd ended: " + r.Err().Error()
			}
			for _, e := range r.Events {
				// Keys on an etcd lease (kube-apiserver's own address) run out by themselves.
				if e.Type == clientv3.EventTypePut || !strings.HasPrefix(string(e.Kv.Key), "/registry/masterleases/") {
					c.writes <- string(e.Kv.Key)
				}
			}
		}
	}()
}

// expectUntouched: nothing answers at central's ports, and nothing was written
// to its etcd since stop.
func (c *centralPlane) expectUntouched() {
	GinkgoHelper()
	Expect(c.up()).To(BeFalse(), "central is stopped")
	Expect(c.controllers.Exited()).To(BeClosed(), "its controllers have exited")
	Expect(c.writes).To(BeEmpty(), "keys written while central was stopped")
}

// start runs central again after a stop. It first checks that nothing reached
// it.
func (c *centralPlane) start(ctx context.Context) {
	GinkgoHelper()
	c.expectUntouched()
	c.seen()
	c.api.Restart()
	c.startControllers()
}

// up reports whether one of central's API servers takes connections.
func (c *centralPlane) up() bool { return c.api.Up() }

// principal is the cell in central, once the CellReconciler lets it renew its
// Lease.
func (c *centralPlane) principal(ctx context.Context, cell string) *rest.Config {
	GinkgoHelper()
	cfg := rest.CopyConfig(c.cfg)
	cfg.Impersonate = rest.ImpersonationConfig{UserName: testenv.ReconciledCellUser(ctx, c, cell), Groups: []string{computev1alpha1.CellsGroup}}
	return cfg
}

// assignments are m's instances in central.
func (c *centralPlane) assignments(ctx context.Context, g Gomega, m *machine) []runtimev1alpha1.MachineInstance {
	list := &runtimev1alpha1.MachineInstanceList{}
	g.Expect(c.List(ctx, list, client.InNamespace(m.Namespace))).To(Succeed())
	var out []runtimev1alpha1.MachineInstance
	for _, i := range list.Items {
		if i.Spec.MachineRef.UID == m.UID {
			out = append(out, i)
		}
	}
	return out
}

// fences are m's Fences in central.
func (c *centralPlane) fences(ctx context.Context, g Gomega, m *machine) []runtimev1alpha1.Fence {
	list := &runtimev1alpha1.FenceList{}
	g.Expect(c.List(ctx, list, client.InNamespace(m.Namespace))).To(Succeed())
	var out []runtimev1alpha1.Fence
	for _, f := range list.Items {
		if f.Spec.MachineRef.UID == m.UID {
			out = append(out, f)
		}
	}
	return out
}
