// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package networkprovider

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	crfake "sigs.k8s.io/controller-runtime/pkg/client/fake"

	networkingv1alpha1 "github.com/ectobase/ectobase/api/networking/v1alpha1"
	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	"github.com/ectobase/ectobase/eri/capability"
	"github.com/ectobase/ectobase/eri/fake"
	corev1alpha1 "github.com/ectobase/ectobase/eri/gen/ectobase/eri/core/v1alpha1"
	networkruntimev1alpha1 "github.com/ectobase/ectobase/eri/gen/ectobase/eri/networkruntime/v1alpha1"
)

// TestACheckAndWhatFollowsFromIt: a failed check takes the readiness. Hosts are still
// assessed by a backend that is only away, and no more by one that turned out to lack a duty:
// delegation, or that it can cut off a lost host.
func TestACheckAndWhatFollowsFromIt(t *testing.T) {
	backend := fake.NewNetworkRuntime()
	backend.SetUnready(true)
	e := &endpoint{conn: fake.Serve(t, backend.Register), interval: 10 * time.Millisecond, timeout: 10 * time.Second}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- e.Start(ctx) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	// checked waits until the endpoint is ready or not, and serves or not, and wants that
	// some checks later too.
	checked := func(when string, ready, serves bool) {
		t.Helper()
		is := func() bool { return e.Ready() == ready && e.serves.Load() == serves }
		for end := time.Now().Add(10 * time.Second); !is(); time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s: ready %t, serves %t, want %t, %t", when, e.Ready(), e.serves.Load(), ready, serves)
			}
		}
		if time.Sleep(10 * e.interval); !is() {
			t.Fatalf("%s, some checks later: ready %t, serves %t, want %t, %t", when, e.Ready(), e.serves.Load(), ready, serves)
		}
	}
	checked("before a check passed", false, false)
	backend.SetUnready(false)
	checked("after a check that passed", true, true)
	backend.SetUnready(true)
	checked("after a failed check", false, true)
	backend.SetUnready(false)
	for _, duty := range []string{capability.Delegation, capability.SubjectFencing} {
		backend.SetCapability(duty, "")
		checked("without "+duty, false, false)
		err := checkEndpoint(t.Context(), e.conn)
		if !errors.Is(err, errDuty) || !strings.Contains(err.Error(), duty) {
			t.Errorf("a check without %s: %v", duty, err)
		}
		p := PluginStatus(&networkingv1alpha1.NetworkPlugin{}, err, metav1.Now())
		if c := p.Conditions[0]; c.Status != metav1.ConditionFalse || !strings.Contains(c.Message, duty) {
			t.Errorf("the NetworkPlugin does not say why it is refused: %+v", c)
		}
		backend.SetCapability(duty, "true")
		checked("with "+duty+" again", true, true)
	}
}

// TestShowEndpointRegistration: once the endpoint is back, a grant that showed the
// outage waits again, but one of an earlier registration is left to refuse: central
// admits no other write of it.
func TestShowEndpointRegistration(t *testing.T) {
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{networkingv1alpha1.AddToScheme, runtimev1alpha1.AddToScheme} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	for registration, want := range map[types.UID]string{"now": runtimev1alpha1.ReasonPending, "before": runtimev1alpha1.ReasonProviderUnavailable} {
		na := &runtimev1alpha1.NetworkAttachment{ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: "web.e1.eth0", UID: "g"},
			Spec: runtimev1alpha1.NetworkAttachmentSpec{PluginRef: &runtimev1alpha1.NetworkPluginReference{Name: "evpn", UID: registration},
				Delegation: &runtimev1alpha1.EpochDelegation{UpToEpoch: 1005}}}
		for typ, reason := range map[string]string{runtimev1alpha1.ConditionReady: runtimev1alpha1.ReasonProviderUnavailable,
			runtimev1alpha1.ConditionDelegated: runtimev1alpha1.ReasonProviderNotReady} {
			meta.SetStatusCondition(&na.Status.Conditions, metav1.Condition{Type: typ, Status: metav1.ConditionFalse, Reason: reason})
		}
		c := crfake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(na).
			WithObjects(na, &networkingv1alpha1.NetworkPlugin{ObjectMeta: metav1.ObjectMeta{Name: "evpn", UID: "now"}}).Build()
		if err := c.Get(t.Context(), client.ObjectKeyFromObject(na), na); err != nil {
			t.Fatal(err)
		}
		r := &grantReconciler{Client: c, reader: c, plugin: "evpn"}
		if err := r.showEndpoint(t.Context(), na, true); err != nil {
			t.Fatal(err)
		}
		if err := c.Get(t.Context(), client.ObjectKeyFromObject(na), na); err != nil {
			t.Fatal(err)
		}
		if got := meta.FindStatusCondition(na.Status.Conditions, runtimev1alpha1.ConditionReady); got == nil || got.Reason != want {
			t.Errorf("a grant of the registration %q: %+v, want %s", registration, got, want)
		}
		if meta.FindStatusCondition(na.Status.Conditions, runtimev1alpha1.ConditionDelegated) == nil && registration == "before" {
			t.Error("the condition of an earlier registration's grant is taken away")
		}
	}
}

// TestABackendThatIsAwaySaysItselfWhy: a check passed before, so the report on a host carries the backend's own answer while its
// endpoint is not ready, and not that nobody could ask it.
func TestABackendThatIsAwaySaysItselfWhy(t *testing.T) {
	backend := fake.NewNetworkRuntime()
	opts := Options{NetworkRuntime: fake.Serve(t, backend.Register), CallTimeout: 10 * time.Second}
	eps := &endpoint{conn: opts.NetworkRuntime}
	ask := assess(opts, eps, networkruntimev1alpha1.NewNetworkRuntimeClient(opts.NetworkRuntime))
	hosts := func() []*corev1alpha1.HostTarget {
		return []*corev1alpha1.HostTarget{{Host: &corev1alpha1.HostIncarnation{Name: "h", Uid: "u"}, Addresses: []string{"10.0.0.1"}}}
	}
	answer := func(when string, ready bool, reason string) {
		t.Helper()
		got, err := ask(t.Context(), hosts())
		if err != nil || len(got) != 1 || got[0].GetReady() != ready || got[0].GetReadyReason() != reason {
			t.Fatalf("%s: %v, %v; want ready %t %q", when, got, err, ready, reason)
		}
		if a := backend.Hosts.Assessed("")[0].GetAddresses(); len(a) != 1 {
			t.Errorf("%s: the backend was not told the host's addresses", when)
		}
	}
	answer("before the first check, which it asks for itself", true, "")

	eps.serves.Store(true)
	backend.SetAway(true)
	answer("away", false, runtimev1alpha1.ReasonProviderUnavailable)
	backend.SetAway(false)
	answer("back", true, "")

	eps.serves.Store(false)
	backend.SetAway(true)
	if got, err := ask(t.Context(), hosts()); err == nil {
		t.Errorf("before a check passed nobody knows what it can do: %v", got)
	}
	backend.SetAway(false)
	backend.SetCapability(capability.SubjectFencing, "")
	if got, err := ask(t.Context(), hosts()); !errors.Is(err, errDuty) {
		t.Errorf("one that cannot cut off a lost host: %v, %v", got, err)
	}
}
