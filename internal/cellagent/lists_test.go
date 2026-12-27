// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package cellagent

import (
	"context"
	"testing"

	coordinationv1 "k8s.io/api/coordination/v1"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	crfake "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
)

// TestCellLetGoReadsTheMachinesGrants: of the grants in the namespace only those of the
// Machine are read, and all of them if the copy does not say which Machine it is of.
func TestCellLetGoReadsTheMachinesGrants(t *testing.T) {
	scheme := listScheme(t)
	grant := func(machine string) client.Object {
		return &runtimev1alpha1.VolumeAttachment{ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: machine + ".e6.disk", Labels: map[string]string{runtimev1alpha1.LabelMachine: machine}},
			Spec: runtimev1alpha1.VolumeAttachmentSpec{AssignmentRef: &runtimev1alpha1.GrantAssignmentReference{Name: machine + ".e5", GrantUID: types.UID("c-disk-of-" + machine)}}}
	}
	read := 0
	cell := crfake.NewClientBuilder().WithScheme(scheme).WithObjects(grant("web"), grant("db")).
		WithInterceptorFuncs(interceptor.Funcs{List: func(ctx context.Context, c client.WithWatch, l client.ObjectList, opts ...client.ListOption) error {
			err := c.List(ctx, l, opts...)
			read += apimeta.LenList(l)
			return err
		}}).Build()
	for _, tc := range []struct {
		name, machine, grant string
		free                 bool
		read                 int
	}{
		{name: "held", machine: "web", grant: "c-disk-of-web", read: 1},
		{name: "let go", machine: "web", grant: "c-other", free: true, read: 1},
		{name: "no label", grant: "c-disk-of-web", read: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			read = 0
			copied := &runtimev1alpha1.VolumeAttachment{ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: "web.e5.disk", Labels: map[string]string{runtimev1alpha1.LabelCentralUID: tc.grant}},
				Spec: runtimev1alpha1.VolumeAttachmentSpec{InstanceName: "web.e5", InstanceUID: "c-asg"}}
			if tc.machine != "" {
				copied.Labels[runtimev1alpha1.LabelMachine] = tc.machine
			}
			free, err := (&Reconciler{PoolReader: cell}).cellLetGo(t.Context(), copied)
			if err != nil || free != tc.free || read != tc.read {
				t.Errorf("free %v, %d read, %v; want %v, %d", free, read, err, tc.free, tc.read)
			}
		})
	}
}

// TestOfLease: a provider's Lease brings back that provider's reports and no others.
func TestOfLease(t *testing.T) {
	scheme := listScheme(t)
	report := func(name string, kind runtimev1alpha1.ProviderKind, provider string) client.Object {
		return &runtimev1alpha1.HostProviderStatus{ObjectMeta: metav1.ObjectMeta{Name: name},
			Spec: runtimev1alpha1.HostProviderStatusSpec{ProviderRef: runtimev1alpha1.ProviderReference{Kind: kind, Name: provider}}}
	}
	cell := crfake.NewClientBuilder().WithScheme(scheme).WithObjects(
		report("a", runtimev1alpha1.ProviderVolumePool, "ssd"), report("b", runtimev1alpha1.ProviderNetworkPlugin, "ssd"),
		report("c", runtimev1alpha1.ProviderVolumePool, "hdd"), report("d", runtimev1alpha1.ProviderMachineRuntime, "ssd")).Build()
	r := &ReportReflector{Pool: Indexed(cell)}
	for lease, want := range map[string]string{runtimev1alpha1.VolumeProviderLeaseName("ssd"): "a", runtimev1alpha1.ProviderLeaseName("ssd"): "b"} {
		reqs := r.ofLease(t.Context(), &coordinationv1.Lease{ObjectMeta: metav1.ObjectMeta{Name: lease}})
		if len(reqs) != 1 || reqs[0].Name != want {
			t.Errorf("%s: %v, want %s", lease, reqs, want)
		}
	}
	if reqs := r.ofLease(t.Context(), &coordinationv1.Lease{}); len(reqs) != 0 {
		t.Errorf("a Lease of no provider: %v", reqs)
	}
}

func listScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := runtimev1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	return scheme
}
