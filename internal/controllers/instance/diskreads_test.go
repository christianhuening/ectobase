// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package instance_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	computev1alpha1 "github.com/ectobase/ectobase/api/compute/v1alpha1"
	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	storagev1alpha1 "github.com/ectobase/ectobase/api/storage/v1alpha1"
	"github.com/ectobase/ectobase/internal/controllers/instance"
	"github.com/ectobase/ectobase/internal/index"
	"github.com/ectobase/ectobase/internal/index/indextest"
	"github.com/ectobase/ectobase/internal/testenv"
)

type diskAPI struct {
	client.Reader
	get func(context.Context, client.ObjectKey, client.Object) error
}

func (a diskAPI) Get(ctx context.Context, key client.ObjectKey, obj client.Object, _ ...client.GetOption) error {
	return a.get(ctx, key, obj)
}

func checkDiskReads(t *testing.T, asked chan string, want ...string) {
	t.Helper()
	close(asked)
	var got []string
	for name := range asked {
		got = append(got, name)
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("reads %v, want %v", got, want)
	}
}

// The first Volume in the spec answers last. Its error still comes first.
func TestDiskReadsOfRunningMachine(t *testing.T) {
	m := &computev1alpha1.Machine{}
	m.Namespace, m.Name, m.UID, m.Status.Epoch = "tenant", "web", "m", 1
	m.Spec.Volumes = []computev1alpha1.MachineVolume{ref("root", "z"), ref("data", "a")}
	a := &runtimev1alpha1.MachineInstance{}
	a.Namespace, a.Name, a.UID = m.Namespace, instance.InstanceName(m, 1), "instance"
	a.Labels = map[string]string{runtimev1alpha1.LabelMachineUID: string(m.UID)}
	a.Spec.Epoch = 1
	a.Status.Delegation = &runtimev1alpha1.InstanceDelegationStatus{Phase: runtimev1alpha1.DelegationPhaseActive}
	c := fake.NewClientBuilder().WithScheme(testenv.Scheme()).WithObjects(m, a).Build()
	synctest.Test(t, func(t *testing.T) {
		first := errors.New("could not read z")
		asked, answer := make(chan string, 2), make(chan struct{})
		r := &instance.Reconciler{Client: indextest.Client(c, index.Machine, index.MachineUID, index.VolumeHolder), APIReader: diskAPI{get: func(_ context.Context, key client.ObjectKey, obj client.Object) error {
			asked <- key.Name
			if key.Name == "z" {
				<-answer
				return first
			}
			return fmt.Errorf("reading %T %s failed", obj, key)
		}}}
		done := make(chan error, 1)
		go func() {
			_, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: client.ObjectKeyFromObject(m)})
			done <- err
		}()
		synctest.Wait()
		if len(asked) != 2 || len(done) != 0 {
			t.Errorf("before the first reply, reads=%d completed passes=%d, want two and zero", len(asked), len(done))
		}
		close(answer)
		if err := <-done; !errors.Is(err, first) {
			t.Errorf("got %v, want the error reading z", err)
		}
		checkDiskReads(t, asked, "z", "a")
	})
}

func TestDiskReadsCancelled(t *testing.T) {
	for _, n := range []int{1, 20} {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		m := &computev1alpha1.Machine{}
		for i := range n {
			name := fmt.Sprintf("disk-%d", i)
			m.Spec.Volumes = append(m.Spec.Volumes, ref(name, name))
		}
		r := &instance.Reconciler{APIReader: diskAPI{get: func(_ context.Context, key client.ObjectKey, _ client.Object) error {
			t.Errorf("started a read of %s after cancellation", key)
			return nil
		}}}
		if c, err := r.Ineligible(ctx, m, 1); c != nil || !errors.Is(err, context.Canceled) {
			t.Errorf("cancelled pass with %d volumes: %v, %v", n, c, err)
		}
	}
}

// Even if every outstanding read succeeds, the disks that did not get a
// turn are unknown. A cancelled pass must not call them missing.
func TestDiskReadsCancelledWhileWaiting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		m := &computev1alpha1.Machine{}
		for i := range 20 {
			name := fmt.Sprintf("disk-%d", i)
			m.Spec.Volumes = append(m.Spec.Volumes, ref(name, name))
		}
		asked, answer := make(chan string, 20), make(chan struct{})
		r := &instance.Reconciler{APIReader: diskAPI{get: func(_ context.Context, key client.ObjectKey, _ client.Object) error {
			asked <- key.Name
			<-answer
			return nil
		}}}
		done := make(chan struct{})
		go func() {
			defer close(done)
			if c, err := r.Ineligible(ctx, m, 1); c != nil || !errors.Is(err, context.Canceled) {
				t.Errorf("cancelled pass: %v, %v", c, err)
			}
		}()
		synctest.Wait()
		before := len(asked)
		cancel()
		synctest.Wait()
		select {
		case <-done:
			t.Error("the pass ended while the API was still answering")
		default:
		}
		close(answer)
		<-done
		if before < 2 || before > 4 || len(asked) != before {
			t.Errorf("%d reads before cancellation, %d in all", before, len(asked))
		}
	})
}

// Missing grants are harmless here: the live record is empty. But that
// record must be read only once the last grant has answered.
func TestDiskReadsBeforeAssignment(t *testing.T) {
	a := &runtimev1alpha1.MachineInstance{}
	a.Namespace, a.Name, a.UID = "tenant", "web.e1", "assignment"
	a.Spec.Volumes = []runtimev1alpha1.InstanceVolume{{AttachmentName: "z"}, {AttachmentName: "a"}}
	c := fake.NewClientBuilder().WithScheme(testenv.Scheme()).Build()
	synctest.Test(t, func(t *testing.T) {
		asked, answer := make(chan string, 2), make(chan struct{})
		record := make(chan struct{}, 1)
		api := diskAPI{get: func(_ context.Context, key client.ObjectKey, obj client.Object) error {
			switch dst := obj.(type) {
			case *runtimev1alpha1.VolumeAttachment:
				asked <- key.Name
				if key.Name == "a" {
					<-answer
				}
				return apierrors.NewNotFound(runtimev1alpha1.Resource("volumeattachments"), key.Name)
			case *runtimev1alpha1.MachineInstance:
				record <- struct{}{}
				a.DeepCopyInto(dst)
				return nil
			}
			return fmt.Errorf("unexpected read of %T %s", obj, key)
		}}
		r := instance.Records{Client: indextest.Client(c, index.MachineUID), Reader: api}
		done := make(chan struct{})
		go func() {
			defer close(done)
			live, grants, err := r.Settle(t.Context(), a, false, nil)
			if err != nil || live == nil || live.UID != a.UID || len(grants) != 0 {
				t.Errorf("settling the empty record: got %v, %v, %v", live, grants, err)
			}
		}()
		synctest.Wait()
		if len(asked) != 2 || len(record) != 0 {
			t.Errorf("before the last reply, reads=%d assignments=%d, want two and zero", len(asked), len(record))
		}
		close(answer)
		<-done
		if len(record) != 1 {
			t.Errorf("%d assignment reads, want one", len(record))
		}
		checkDiskReads(t, asked, "a", "z")
	})
}

// Hold every reply until all callers are waiting. There should be more than
// one in flight, but a Machine must not take twenty at once.
func TestDiskReadsForEligibility(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := &computev1alpha1.Machine{}
		m.Namespace = "tenant"
		var want, names []string
		for i := range 20 {
			name := fmt.Sprintf("vol-%d", i)
			names = append(names, name)
			m.Spec.Volumes = append(m.Spec.Volumes, ref(name, name))
			want = append(want, fmt.Sprintf("volume %s: Volume %s does not exist", name, name))
		}
		asked, answer := make(chan string, len(want)), make(chan struct{})
		r := &instance.Reconciler{APIReader: diskAPI{get: func(_ context.Context, key client.ObjectKey, obj client.Object) error {
			if _, ok := obj.(*storagev1alpha1.Volume); !ok || key.Namespace != "tenant" {
				return fmt.Errorf("unexpected read of %T %s", obj, key)
			}
			asked <- key.Name
			<-answer
			return apierrors.NewNotFound(storagev1alpha1.Resource("volumes"), key.Name)
		}}}
		done := make(chan struct{})
		go func() {
			defer close(done)
			c, err := r.Ineligible(t.Context(), m, 1)
			if err != nil || c == nil || c.Reason != computev1alpha1.ReasonNoProvider || c.Message != strings.Join(want, "; ") {
				t.Errorf("missing volumes in spec order: got %+v, %v", c, err)
			}
		}()
		synctest.Wait()
		if got := len(asked); got < 2 || got > 4 {
			t.Errorf("%d disk reads in flight, want two to four", got)
		}
		close(answer)
		<-done
		checkDiskReads(t, asked, names...)
	})
}
