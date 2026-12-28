// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package instance

import (
	"slices"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	computev1alpha1 "github.com/ectobase/ectobase/api/compute/v1alpha1"
	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	storagev1alpha1 "github.com/ectobase/ectobase/api/storage/v1alpha1"
)

// TestVolumeStatus: what the host says of a disk counts for the attachment of now alone.
func TestVolumeStatus(t *testing.T) {
	const uid = "0b7e4f2a-1c3d-4e5f-8a9b-000000000001"
	const serial = "0b7e4f2a-1c3d-4e5f-8"
	const none = "the VM's host does not have the volume yet"
	m := &computev1alpha1.Machine{ObjectMeta: metav1.ObjectMeta{Name: "web", UID: "m"}}
	m.Spec.Volumes = []computev1alpha1.MachineVolume{{Name: "data"}}
	grant := func(name string, volume types.UID, from, upTo int64, change ...func(*runtimev1alpha1.VolumeAttachment)) client.Object {
		va := &runtimev1alpha1.VolumeAttachment{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: map[string]string{storagev1alpha1.LabelVolumeUID: string(volume)}}}
		va.Spec.Volume, va.Spec.Epoch = "data", from
		if upTo > 0 {
			va.Spec.Delegation = &runtimev1alpha1.EpochDelegation{UpToEpoch: upTo}
		}
		for _, c := range change {
			c(va)
		}
		return va
	}
	deleting := func(va *runtimev1alpha1.VolumeAttachment) { va.DeletionTimestamp = ptr.To(metav1.Now()) }
	now := GrantName(m, 5, "data")
	says := func(volume types.UID, epoch int64, attached bool, message string) runtimev1alpha1.InstanceVolumeStatus {
		return runtimev1alpha1.InstanceVolumeStatus{Name: "data", VolumeUID: volume, Epoch: epoch, Attached: attached, Message: message}
	}
	shows := func(volume types.UID, serial string, attached bool, message string) computev1alpha1.MachineVolumeStatus {
		return computev1alpha1.MachineVolumeStatus{Name: "data", VolumeUID: volume, Serial: serial, Attached: attached, Message: message}
	}
	for name, tc := range map[string]struct {
		grants []client.Object
		host   []runtimev1alpha1.InstanceVolumeStatus
		want   []computev1alpha1.MachineVolumeStatus
	}{
		"no grant yet":                {nil, []runtimev1alpha1.InstanceVolumeStatus{says(uid, 3, true, "")}, []computev1alpha1.MachineVolumeStatus{shows("", "", false, none)}},
		"its host is silent":          {[]client.Object{grant(now, uid, 3, 9)}, nil, []computev1alpha1.MachineVolumeStatus{shows(uid, serial, false, none)}},
		"the first epoch":             {[]client.Object{grant(now, uid, 3, 9)}, []runtimev1alpha1.InstanceVolumeStatus{says(uid, 3, true, "")}, []computev1alpha1.MachineVolumeStatus{shows(uid, serial, true, "")}},
		"the last of the range":       {[]client.Object{grant(now, uid, 3, 9)}, []runtimev1alpha1.InstanceVolumeStatus{says(uid, 9, true, "")}, []computev1alpha1.MachineVolumeStatus{shows(uid, serial, true, "")}},
		"an earlier attachment":       {[]client.Object{grant(now, uid, 3, 9)}, []runtimev1alpha1.InstanceVolumeStatus{says(uid, 2, true, "")}, []computev1alpha1.MachineVolumeStatus{shows(uid, serial, false, none)}},
		"beyond the range":            {[]client.Object{grant(now, uid, 3, 9)}, []runtimev1alpha1.InstanceVolumeStatus{says(uid, 10, true, "")}, []computev1alpha1.MachineVolumeStatus{shows(uid, serial, false, none)}},
		"another volume":              {[]client.Object{grant(now, uid, 3, 9)}, []runtimev1alpha1.InstanceVolumeStatus{says("other", 3, true, "")}, []computev1alpha1.MachineVolumeStatus{shows(uid, serial, false, none)}},
		"on its way":                  {[]client.Object{grant(now, uid, 3, 0)}, []runtimev1alpha1.InstanceVolumeStatus{says(uid, 3, false, "waits")}, []computev1alpha1.MachineVolumeStatus{shows(uid, serial, false, "waits")}},
		"another under its name":      {[]client.Object{grant("old", "old", 1, 4), grant(now, uid, 3, 9)}, []runtimev1alpha1.InstanceVolumeStatus{says(uid, 3, false, "waits"), says("old", 1, true, "the guest has it")}, []computev1alpha1.MachineVolumeStatus{shows(uid, serial, false, "waits"), shows("old", "old", true, "the guest has it")}},
		"it comes back":               {[]client.Object{grant(now, uid, 3, 9, deleting)}, []runtimev1alpha1.InstanceVolumeStatus{says(uid, 3, true, "")}, []computev1alpha1.MachineVolumeStatus{shows("", "", false, none), shows(uid, serial, true, "the Machine gave the volume up, and its host has not let go of it yet")}},
		"one that left, unreported":   {[]client.Object{grant("old", "old", 1, 4, deleting), grant(now, uid, 3, 9)}, []runtimev1alpha1.InstanceVolumeStatus{says(uid, 3, true, "")}, []computev1alpha1.MachineVolumeStatus{shows(uid, serial, true, "")}},
		"one whose grant is gone":     {[]client.Object{grant(now, uid, 3, 9)}, []runtimev1alpha1.InstanceVolumeStatus{says(uid, 3, true, ""), says("old", 1, true, "stuck")}, []computev1alpha1.MachineVolumeStatus{shows(uid, serial, true, "")}},
		"beside a grant of no volume": {[]client.Object{&runtimev1alpha1.NetworkAttachment{}, grant(now, uid, 3, 9)}, []runtimev1alpha1.InstanceVolumeStatus{says(uid, 3, true, "")}, []computev1alpha1.MachineVolumeStatus{shows(uid, serial, true, "")}},
	} {
		t.Run(name, func(t *testing.T) {
			a := &runtimev1alpha1.MachineInstance{Spec: runtimev1alpha1.MachineInstanceSpec{Epoch: 5}, Status: runtimev1alpha1.MachineInstanceStatus{Volumes: tc.host}}
			if got := volumeStatus(m, a, tc.grants); !slices.Equal(got, tc.want) {
				t.Errorf("got  %+v\nwant %+v", got, tc.want)
			}
		})
	}
	if got := volumeStatus(m, nil, nil); !slices.Equal(got, []computev1alpha1.MachineVolumeStatus{shows("", "", false, none)}) {
		t.Errorf("without an assignment: %+v", got)
	}

	// A change of the disks alone is written.
	a := &runtimev1alpha1.MachineInstance{Spec: runtimev1alpha1.MachineInstanceSpec{Epoch: 5}, Status: runtimev1alpha1.MachineInstanceStatus{Volumes: []runtimev1alpha1.InstanceVolumeStatus{says(uid, 3, true, "")}}}
	m.Status.State = computev1alpha1.MachineStatePending
	m.Status.Volumes = []computev1alpha1.MachineVolumeStatus{shows(uid, serial, false, none)}
	grants := []client.Object{grant(now, uid, 3, 9)}
	got := projectStatus(m, a, grants, nil, nil, nil, metav1.Now())
	if got == nil || len(got.Status.Volumes) != 1 || !*got.Status.Volumes[0].Attached || *got.Status.Volumes[0].Serial != serial {
		t.Fatalf("got %+v, want the disk attached", got)
	}
	m.Status.Volumes[0] = shows(uid, serial, true, "")
	if got := projectStatus(m, a, grants, nil, nil, nil, metav1.Now()); got != nil {
		t.Errorf("the same was written again: %+v", got.Status)
	}
}
