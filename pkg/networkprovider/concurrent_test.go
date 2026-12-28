// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package networkprovider_test

import (
	"context"
	"fmt"
	"sync"

	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/sets"
	"sigs.k8s.io/controller-runtime/pkg/client"

	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	"github.com/ectobase/ectobase/pkg/networkprovider"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("grants served at once", func() {
	It("does not let a slow Prepare hold up another grant", func() {
		b := newBackend()
		ns := newNamespace()
		slow := &slowPrepare{of: "slow", began: make(chan struct{}), end: make(chan struct{})}
		b.start(func(o *networkprovider.Options) { slow.Hooks, o.Hooks = o.Hooks, slow })
		end := sync.OnceFunc(func() { close(slow.end) })
		DeferCleanup(end)

		first := b.newGrant(ns, "slow", true)
		Eventually(slow.began).Should(BeClosed())
		delegated(b.newGrant(ns, "web", true))
		Expect(central.Get(ctx, client.ObjectKeyFromObject(first), first)).To(Succeed())
		Expect(first.Status.Context).To(BeEmpty())

		end()
		delegated(first)
	})

	It("prepares one grant of an interface while it releases another", func() {
		b := newBackend()
		ns := newNamespace()
		lease := &sharedLease{grants: sets.New[types.UID]()}
		b.start(func(o *networkprovider.Options) { lease.Hooks, o.Hooks = o.Hooks, lease })

		epoch := int64(1)
		old := b.newGrants(ns, "web", epoch, true, 1)[0]
		delegated(old)
		for range 10 {
			overlapped := lease.meet()
			epoch += runtimev1alpha1.DelegatedEpochs + 1
			next := b.newGrants(ns, "web", epoch, true, 1)[0]
			Expect(central.Delete(ctx, old)).To(Succeed())
			Eventually(overlapped).Should(BeClosed())

			delegated(next)
			Eventually(func() error { return central.Get(ctx, client.ObjectKeyFromObject(old), old) }).Should(Satisfy(isNotFound))
			address, grants := lease.state()
			Expect(grants).To(ConsistOf(next.UID))
			Expect(string(next.Status.Context)).To(Equal(address))
			d := b.network.Delegation(subject("web"))
			Expect(d.Ended).To(BeFalse())
			Expect(d.UpToEpoch).To(Equal(next.Spec.Delegation.UpToEpoch))
			old = next
		}

		Expect(central.Delete(ctx, old)).To(Succeed())
		Eventually(func() error { return central.Get(ctx, client.ObjectKeyFromObject(old), old) }).Should(Satisfy(isNotFound))
		_, grants := lease.state()
		Expect(grants).To(BeEmpty())
		Expect(b.network.Delegation(subject("web")).Ended).To(BeTrue())
	})
})

// slowPrepare has Prepare for the Machine of wait until end is closed.
type slowPrepare struct {
	networkprovider.Hooks
	of         string
	once       sync.Once
	began, end chan struct{}
}

func (h *slowPrepare) Prepare(ctx context.Context, na *runtimev1alpha1.NetworkAttachment) ([]byte, error) {
	if na.Labels[runtimev1alpha1.LabelMachine] == h.of {
		h.once.Do(func() { close(h.began) })
		select {
		case <-h.end:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return h.Hooks.Prepare(ctx, na)
}

// sharedLease gives all grants of its one interface the same address, and frees it with the
// last of them, as Hooks asks for.
type sharedLease struct {
	networkprovider.Hooks

	mu     sync.Mutex
	given  int
	grants sets.Set[types.UID]

	// What came since meet, and what is closed once that is a Prepare and a Release.
	came sets.Set[string]
	both chan struct{}
}

// meet has the next Prepare and the next Release wait for each other. The channel is closed
// once both are being served.
func (h *sharedLease) meet() <-chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.came, h.both = sets.New[string](), make(chan struct{})
	return h.both
}

func (h *sharedLease) wait(ctx context.Context, call string) error {
	h.mu.Lock()
	both := h.both
	if both != nil && !h.came.Has(call) {
		if h.came.Insert(call); len(h.came) == 2 {
			close(both)
		}
	}
	h.mu.Unlock()
	if both == nil {
		return nil
	}
	select {
	case <-both:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (h *sharedLease) Prepare(ctx context.Context, na *runtimev1alpha1.NetworkAttachment) ([]byte, error) {
	if err := h.wait(ctx, "Prepare"); err != nil {
		return nil, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.grants) == 0 {
		h.given++
	}
	h.grants.Insert(na.UID)
	return []byte(h.address()), nil
}

func (h *sharedLease) Release(ctx context.Context, na *runtimev1alpha1.NetworkAttachment) error {
	if err := h.wait(ctx, "Release"); err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.grants.Delete(na.UID)
	return nil
}

func (h *sharedLease) address() string { return fmt.Sprintf("address %d", h.given) }

func (h *sharedLease) state() (address string, grants []types.UID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.address(), h.grants.UnsortedList()
}
