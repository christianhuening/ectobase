// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package lifecycle

import (
	"context"
	"errors"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	computev1alpha1 "github.com/ectobase/ectobase/api/compute/v1alpha1"
	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
)

// web's cell asks for a move off host-1. It is the only host of g1.
func drainWithTwoGroups(t *testing.T) (*drained, *computev1alpha1.ComputeCell, *computev1alpha1.ComputeCell) {
	t.Helper()
	d := newDrained(t, "web")
	d.change("web", func(a *runtimev1alpha1.MachineInstance) {
		a.Status.Host, a.Status.HostMigrationGroup = "host-1", "g1"
		a.Status.HostCapabilities = []string{runtimev1alpha1.HostCapabilityLiveMigration}
		a.Status.State = runtimev1alpha1.InstanceStateRunning
		a.Status.Execution = &runtimev1alpha1.InstanceExecution{Epoch: 2, HostRef: &runtimev1alpha1.HostReference{Name: "host-1", UID: "u1", Generation: "x"}}
		a.Status.Delegation.Subjects = &runtimev1alpha1.DelegatedSubjects{
			Volumes: []runtimev1alpha1.FenceVolume{{VolumeUID: "v1", Pool: "ssd", UpToEpoch: 1002}},
		}
	})
	from := &computev1alpha1.ComputeCell{}
	if err := d.Get(t.Context(), client.ObjectKey{Name: "cell-a"}, from); err != nil {
		t.Fatal(err)
	}
	from.Status.Conditions = []metav1.Condition{
		{Type: computev1alpha1.ConditionConnected, Status: metav1.ConditionTrue},
		{Type: computev1alpha1.ConditionTrusted, Status: metav1.ConditionTrue},
		{Type: computev1alpha1.ConditionHealthReported, Status: metav1.ConditionTrue},
	}
	from.Status.Health = &computev1alpha1.CellHealth{Hosts: computev1alpha1.CellHostCounts{Total: 1}}
	from.Status.Hosts = []computev1alpha1.CellHost{{Name: "host-1", UID: "u1", Generation: "x", MigrationGroup: ptr.To("g1")}}
	to := &computev1alpha1.ComputeCell{ObjectMeta: metav1.ObjectMeta{Name: "cell-b", UID: "uid-b"}, Status: from.DeepCopy().Status}
	to.Status.Hosts = []computev1alpha1.CellHost{{Name: "host-2", UID: "u2", Generation: "x", MigrationGroup: ptr.To("g2")}}
	return d, from, to
}

type noCellList struct{ client.Reader }

func (r noCellList) List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
	if _, ok := list.(*computev1alpha1.ComputeCellList); ok {
		return errors.New("cell list unavailable")
	}
	return r.Reader.List(ctx, list, opts...)
}

func (d *drained) reportCells(from, to *computev1alpha1.ComputeCell) {
	d.Helper()
	if err := d.Update(d.Context(), from); err != nil {
		d.Fatal(err)
	}
	if err := d.Create(d.Context(), to); err != nil {
		d.Fatal(err)
	}
}

func (d *drained) oldClass(name string, modes ...runtimev1alpha1.MigrationMode) {
	d.Helper()
	a := &runtimev1alpha1.MachineInstance{}
	if err := d.Get(d.Context(), client.ObjectKey{Namespace: "tenant-a", Name: name + ".e1"}, a); err != nil {
		d.Fatal(err)
	}
	a.Spec.Class.Name = "old"
	a.Spec.Class.Migration = &runtimev1alpha1.InstanceClassMigration{Modes: modes}
	if err := d.Update(d.Context(), a); err != nil {
		d.Fatal(err)
	}
}

// A Machine keeps its class across epochs. A class that once left
// Offline out of its list must not keep the Machine on a drained host.
func TestDrainWithAnOlderClass(t *testing.T) {
	for name, tc := range map[string]struct {
		modes    []runtimev1alpha1.MigrationMode
		attempts int32
		want     computev1alpha1.MigrationMode
		why      string
	}{
		"empty":                {want: offline, why: "class old does not allow Live"},
		"one failed transfer":  {modes: []runtimev1alpha1.MigrationMode{"Live"}, attempts: 1, want: live},
		"two failed transfers": {modes: []runtimev1alpha1.MigrationMode{"Live"}, attempts: 2, want: offline, why: "earlier live attempt"},
	} {
		t.Run(name, func(t *testing.T) {
			d, from, to := drainWithTwoGroups(t)
			to.Status.Hosts[0].MigrationGroup = ptr.To("g1")
			d.reportCells(from, to)
			d.oldClass("web", tc.modes...)
			if tc.attempts > 0 {
				m := d.machine("web")
				m.Status.Migration = &computev1alpha1.MachineMigrationStatus{
					SourceEpoch: 1, LiveAttempts: tc.attempts, EndTime: ptr.To(metav1.NewTime(d.now.Add(-d.retryDelay()))),
				}
				if err := d.Status().Update(t.Context(), m); err != nil {
					t.Fatal(err)
				}
			}
			if !d.looks("web") {
				t.Fatalf("no move starts: %+v", d.machine("web").Status.Conditions)
			}
			st := d.machine("web").Status.Migration
			if st.Mode != tc.want || !strings.Contains(st.OfflineReason, tc.why) {
				t.Fatalf("got %+v, want %s with reason %q", st, tc.want, tc.why)
			}
		})
	}
}

func TestDrainWithoutAnotherHostOfTheGroup(t *testing.T) {
	type cell = computev1alpha1.ComputeCell
	for name, tc := range map[string]struct {
		change func(*drained, *cell, *cell)
		want   computev1alpha1.MigrationMode
	}{
		"two different groups": {want: offline},
		"a host with no group": {want: offline, change: func(_ *drained, _, to *cell) {
			to.Status.Hosts[0].MigrationGroup = ptr.To("")
		}},
		"another host of the group, though full": {want: live, change: func(_ *drained, _, to *cell) {
			to.Status.Hosts[0].MigrationGroup = ptr.To("g1")
		}},
		"a host of the same name in another cell": {want: live, change: func(_ *drained, _, to *cell) {
			to.Status.Hosts[0].Name, to.Status.Hosts[0].MigrationGroup = "host-1", ptr.To("g1")
		}},
		"cannot list cells": {want: live, change: func(d *drained, _, _ *cell) {
			d.APIReader = noCellList{d.APIReader}
		}},
		"group not reported": {want: live, change: func(_ *drained, _, to *cell) {
			to.Status.Hosts[0].MigrationGroup = nil
		}},
		"stale source group": {want: live, change: func(_ *drained, from, _ *cell) {
			from.Status.Hosts[0].MigrationGroup = ptr.To("g2")
		}},
		"stale health report": {want: live, change: func(_ *drained, _, to *cell) {
			meta.FindStatusCondition(to.Status.Conditions, computev1alpha1.ConditionHealthReported).Status = metav1.ConditionFalse
		}},
		"health for an earlier generation": {want: live, change: func(_ *drained, _, to *cell) {
			to.Generation = 2
			meta.FindStatusCondition(to.Status.Conditions, computev1alpha1.ConditionHealthReported).ObservedGeneration = 1
		}},
		"disconnected cell": {want: live, change: func(_ *drained, _, to *cell) {
			meta.FindStatusCondition(to.Status.Conditions, computev1alpha1.ConditionConnected).Status = metav1.ConditionFalse
		}},
		"a retired cell no longer reports": {want: offline, change: func(_ *drained, _, to *cell) {
			to.Spec.Lifecycle = computev1alpha1.CellRetired
			to.Status = computev1alpha1.ComputeCellStatus{Conditions: []metav1.Condition{{Type: computev1alpha1.ConditionRetired, Status: metav1.ConditionTrue}}}
		}},
		"incomplete list": {want: live, change: func(_ *drained, _, to *cell) {
			to.Status.Health.Hosts.Total++
		}},
		"Live was asked for": {want: live, change: func(d *drained, _, _ *cell) {
			m := d.machine("web")
			m.Annotations = map[string]string{computev1alpha1.AnnotationMigrate: "1", computev1alpha1.AnnotationMigrateMode: string(live)}
			if err := d.Update(d.Context(), m); err != nil {
				d.Fatal(err)
			}
		}},
		"an older class lists only Live": {want: offline, change: func(d *drained, _, _ *cell) {
			d.oldClass("web", runtimev1alpha1.MigrationModeLive)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			d, from, to := drainWithTwoGroups(t)
			if tc.change != nil {
				tc.change(d, from, to)
			}
			d.reportCells(from, to)
			d.looks("web")
			st := d.machine("web").Status.Migration
			if st == nil || st.Mode != tc.want || tc.want == offline && !strings.Contains(st.OfflineReason, "g1") {
				t.Fatalf("first attempt %+v, want %s and the reason if offline", st, tc.want)
			}
		})
	}
}
