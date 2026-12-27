// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package celllifecycle

import (
	"slices"

	"k8s.io/apimachinery/pkg/api/meta"

	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	"github.com/ectobase/ectobase/internal/controllers/lifecycle"
)

// missingWrites are the volumes of the range whose last writes may be missing, once the
// record is e: those on record, which never go, and
//   - as e cuts its epoch off because of a host that was not sure (ReleaseUnsure), each
//     volume that was not released yet
//   - of a live migration's target, each volume of which nobody confirmed that the source
//     gave it up with every write in it: neither that it did, nor that the guest had been
//     told of no other write (memoryMatches in pkg/computelet has the same rule)
//
// A source whose guest went to another cell says it too. Central asks it only if the
// target did not take over (lifecycle's showMissingWrites).
func (s *state) missingWrites(e *runtimev1alpha1.InstanceExecution) []runtimev1alpha1.MissingWrites {
	was := s.record()
	if was == nil {
		return nil
	}
	list := slices.Clone(was.MissingWrites)
	cuts := e.Epoch == was.Epoch && e.FenceReason == runtimev1alpha1.FenceReasonReleaseUnsure
	drops := e.Epoch == was.Epoch && (e.Release != nil && e.Release.Reason == runtimev1alpha1.ExecutionMemoryDropped || memoryDropped(s.current()))
	source, durable := "", false // of a guest from another cell nothing more is known
	if p := was.Previous; p != nil && p.Reason == runtimev1alpha1.ExecutionMigration {
		source, durable = hostName(p.HostRef), p.DurableWrites
	}
	// All of a target's volumes at once, for one warning: the word for each may come on its own.
	settled := drops || e.Epoch != was.Epoch || e.Release != nil || e.FenceReason != "" || s.ending() ||
		!slices.ContainsFunc(entries(was), func(en entry) bool {
			g := s.grantOf(en)
			return g != nil && en.volume != "" && g.Object.(*runtimev1alpha1.VolumeAttachment).Status.Handover == nil
		})
	for _, en := range entries(was) {
		g := s.grantOf(en)
		if g == nil || en.volume == "" {
			continue // nothing wrote for it
		}
		m := runtimev1alpha1.MissingWrites{VolumeUID: en.volume, Epoch: en.epoch}
		h := g.Object.(*runtimev1alpha1.VolumeAttachment).Status.Handover
		switch {
		case !durable && (h != nil && !h.Complete && settled || h == nil && drops):
			m.Host = source
		case cuts && !g.released():
			m.Host = hostName(e.HostRef)
		default:
			continue
		}
		i := slices.IndexFunc(list, func(o runtimev1alpha1.MissingWrites) bool { return o.VolumeUID == m.VolumeUID })
		switch {
		case i < 0:
			list = append(list, m)
		case list[i].Epoch < m.Epoch:
			list[i] = m
		}
	}
	return list
}

// memoryDropped: x, nil if it is gone, asks for the end of its epoch for that reason.
func memoryDropped(x *runtimev1alpha1.MachineInstance) bool {
	return x != nil && meta.IsStatusConditionTrue(x.Status.Conditions, runtimev1alpha1.ConditionRecoveryRequested) &&
		lifecycle.RequestedReason(x) == lifecycle.EndingMemoryDropped
}

func hostName(ref *runtimev1alpha1.HostReference) string {
	if ref == nil {
		return ""
	}
	return ref.Name
}
