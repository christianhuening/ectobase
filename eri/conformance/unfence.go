// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package conformance

import (
	"testing"

	"google.golang.org/grpc/codes"

	"github.com/ectobase/ectobase/eri/eristatus"
	corev1alpha1 "github.com/ectobase/ectobase/eri/gen/ectobase/eri/core/v1alpha1"
	volumeruntimev1alpha1 "github.com/ectobase/ectobase/eri/gen/ectobase/eri/volumeruntime/v1alpha1"
)

// simultaneous is how often a row makes two calls at the same time.
const simultaneous = 10

const (
	blockStands = volumeruntimev1alpha1.FenceBlock_FENCE_BLOCK_STANDS
	blockLifted = volumeruntimev1alpha1.FenceBlock_FENCE_BLOCK_LIFTED
)

// unfences makes u, which must succeed, and returns what stands then.
func (d *delegated) unfences(u unfenceCall, when string) volumeruntimev1alpha1.FenceBlock {
	d.t.Helper()
	block, err := d.unfence(d.t.Context(), u)
	expectOK(d.t, err, "Unfence "+when)
	if block == volumeruntimev1alpha1.FenceBlock_FENCE_BLOCK_UNSPECIFIED {
		d.t.Fatalf("Unfence %s does not say what stands", when)
	}
	return block
}

func (d *delegated) expectBlock(u unfenceCall, want volumeruntimev1alpha1.FenceBlock, when string) {
	d.t.Helper()
	if got := d.unfences(u, when); got != want {
		d.t.Fatalf("Unfence %s: %v, want %v", when, got, want)
	}
}

// unfenceRows checks how a Fence ends. Those on the addresses of a host need a backend
// that blocks them; the others hold for every one.
func unfenceRows(t *testing.T, s delegationSuite) {
	acq := s.acquireVerb
	// fenced is a subject that a cell held at 11, on the host returned, until it fenced
	// that epoch, with the host's address.
	fenced := func(t *testing.T) (*delegated, *corev1alpha1.Delegation, *corev1alpha1.HostTarget) {
		t.Helper()
		sub := s.subject(t)
		if sub.unfence == nil {
			t.Skip("the backend has no Unfence")
		}
		h := testHost()
		d := sub.give(newDelegation(delegatedBase, delegatedEnd))
		sub.serves(at(d, 11).on(h), "of the cell")
		sub.mustFence(fenceCall{upTo: 11, cell: ref(d), addresses: h.GetAddresses(), exclusion: true})
		return sub, d, h
	}
	needsAddressFences := func(t *testing.T) {
		t.Helper()
		if s.noAddressFences {
			t.Skip("the backend does not fence by address")
		}
	}
	// over checks that epoch 11 stays fenced, and that the next holder is served.
	over := func(t *testing.T, sub *delegated, d *corev1alpha1.Delegation) {
		t.Helper()
		expectRefused(t, sub.tryAcquire(at(d, 11)), eristatus.ReasonFenced, acq+" at the fenced epoch after Unfence")
		sub.serves(at(d, 12), "above the watermark after Unfence")
	}

	t.Run("Unfence says what stands of a Fence, and never lowers the watermark", func(t *testing.T) {
		for what, u := range map[string]unfenceCall{"that asks": {}, "after the host let go": {letGo: true}} {
			sub, d, _ := fenced(t)
			u.upTo, u.cell = 11, ref(d)
			sub.unfences(u, what)
			over(t, sub, d)
		}
	})

	t.Run("a forced Unfence lifts all that stands, and again", func(t *testing.T) {
		sub, d, _ := fenced(t)
		forced := unfenceCall{upTo: 11, cell: ref(d), forced: true}
		for range 2 {
			sub.expectBlock(forced, blockLifted, "that is forced")
		}
		if s.restart != nil {
			sub.restart()
		}
		sub.expectBlock(unfenceCall{upTo: 11, cell: ref(d)}, blockLifted, "after a forced one")
		over(t, sub, d)
	})

	t.Run("a forced Unfence before the Fence records the epoch, and the next holder is served", func(t *testing.T) {
		sub := s.subject(t)
		if sub.unfence == nil {
			t.Skip("the backend has no Unfence")
		}
		h := testHost()
		d := sub.give(newDelegation(delegatedBase, delegatedEnd))
		sub.serves(at(d, 11).on(h), "of the cell")
		sub.expectBlock(unfenceCall{upTo: 11, cell: ref(d)}, blockStands, "of a Fence that never came")
		sub.serves(at(d, 11).on(h), "after an Unfence that asks")
		sub.expectBlock(unfenceCall{upTo: 11, cell: ref(d), letGo: true}, blockStands, "of a Fence that never came, after the host let go")
		sub.serves(at(d, 11).on(h), "after an Unfence of a Fence that never came")
		sub.expectBlock(unfenceCall{upTo: 11, cell: ref(d), forced: true}, blockLifted, "that is forced")
		over(t, sub, d)
		sub.expectServed(h, true, "after a forced Unfence")
	})

	// No order of the two may leave a block. Nothing here proves that a backend handles
	// them one after the other: each round is a chance to catch one that does not.
	t.Run("a Fence and a forced Unfence at the same time leave no block", func(t *testing.T) {
		for range simultaneous {
			sub := s.subject(t)
			if sub.unfence == nil {
				t.Skip("the backend has no Unfence")
			}
			h := testHost()
			d := sub.give(newDelegation(delegatedBase, delegatedEnd))
			sub.serves(at(d, 11).on(h), "of the cell")
			fenced := make(chan error, 1)
			fence := fenceCall{upTo: 11, cell: ref(d), addresses: h.GetAddresses(), exclusion: true}
			// The embedded one: the other notes the call for the end of the row.
			go func() { fenced <- sub.delegable.fence(t.Context(), fence) }()
			block, err := sub.unfence(t.Context(), unfenceCall{upTo: 11, cell: ref(d), forced: true})
			sub.fences = append(sub.fences, fence)
			expectOK(t, <-fenced, "a Fence beside a forced Unfence")
			expectOK(t, err, "a forced Unfence beside a Fence")
			if block != blockLifted {
				t.Fatalf("a forced Unfence beside a Fence: %v, want %v", block, blockLifted)
			}
			sub.expectBlock(unfenceCall{upTo: 11, cell: ref(d)}, blockLifted, "after both")
			sub.expectServed(h, true, "after both")
			over(t, sub, d)
		}
	})

	t.Run("central's forced Unfence before its Fence ends the delegation", func(t *testing.T) {
		sub := s.subject(t)
		if sub.unfence == nil {
			t.Skip("the backend has no Unfence")
		}
		d := sub.give(newDelegation(delegatedBase, delegatedEnd))
		sub.serves(at(d, 11), "of the cell")
		_, err := sub.unfence(t.Context(), unfenceCall{upTo: 12, forced: true})
		expectRefused(t, err, eristatus.ReasonDelegatedRangeNotCovered, "central's forced Unfence short of the end")
		sub.serves(at(d, 11), "after central's refused Unfence")
		sub.expectBlock(unfenceCall{upTo: delegatedEnd, ends: ended(d), forced: true}, blockLifted, "of the whole range, forced")
		expectRefused(t, sub.tryAcquire(at(d, 12)), eristatus.ReasonDelegationEnded, acq+" after central's forced Unfence")
	})

	t.Run("a wrong Unfence is InvalidArgument", func(t *testing.T) {
		sub, d, _ := fenced(t)
		for what, u := range map[string]unfenceCall{
			"without an epoch":                {cell: ref(d), forced: true},
			"of a cell that ends the range":   {upTo: 11, cell: ref(d), ends: ended(d), forced: true},
			"that ends more than it is about": {upTo: 11, ends: ended(d), forced: true},
			"that asks for more than that":    {upTo: 11, ends: ended(d)},
		} {
			_, err := sub.unfence(t.Context(), u)
			expectCode(t, err, codes.InvalidArgument, "Unfence "+what)
		}
	})

	t.Run("a block of an address STANDS until the host let go or Unfence is forced, and does not come back", func(t *testing.T) {
		needsAddressFences(t)
		for what, u := range map[string]unfenceCall{"after the host let go": {letGo: true}, "that is forced": {forced: true}} {
			sub, d, h := fenced(t)
			own := unfenceCall{upTo: 11, cell: ref(d)}
			sub.expectBlock(own, blockStands, "that asks")
			sub.expectServed(h, false, "after an Unfence that asks")
			u.upTo, u.cell = own.upTo, own.cell
			sub.unfences(u, what)
			sub.expectServed(h, true, "after an Unfence "+what)
			sub.mustFence(fenceCall{upTo: 11, cell: ref(d), addresses: h.GetAddresses(), exclusion: true})
			sub.expectServed(h, true, "after a late Fence, which came after an Unfence "+what)

			// The next epoch's is a Fence of its own.
			sub.serves(at(d, 12).on(h), "on the same host after its block was lifted")
			sub.mustFence(fenceCall{upTo: 12, cell: ref(d), addresses: h.GetAddresses(), exclusion: true})
			sub.expectServed(h, false, "after the next epoch's Fence")
		}
	})

	t.Run("an address that two Fences block is free with the last of them", func(t *testing.T) {
		needsAddressFences(t)
		sub, d, h := fenced(t)
		sub.mustFence(fenceCall{upTo: 12, cell: ref(d), addresses: h.GetAddresses()})
		other, e, _ := fenced(t)
		other.mustFence(fenceCall{upTo: 12, cell: ref(e), addresses: h.GetAddresses()})

		sub.unfences(unfenceCall{upTo: 12, cell: ref(d), letGo: true}, "of the later Fence")
		sub.expectBlock(unfenceCall{upTo: 11, cell: ref(d)}, blockStands, "of the earlier Fence")
		sub.expectServed(h, false, "with a Fence of the same subject left")
		sub.unfences(unfenceCall{upTo: 11, cell: ref(d), letGo: true}, "of the earlier Fence")
		sub.expectServed(h, false, "with a Fence of another subject left")
		other.unfences(unfenceCall{upTo: 12, cell: ref(e), letGo: true}, "of the other subject's Fence")
		sub.expectServed(h, true, "without a Fence left")
	})

	t.Run("an Unfence lifts the caller's own Fence only", func(t *testing.T) {
		needsAddressFences(t)
		sub := s.subject(t)
		before := testHost()
		sub.mustFence(fenceCall{upTo: 5, addresses: before.GetAddresses()})
		d := sub.give(newDelegation(delegatedBase, delegatedEnd))
		own := testHost()
		sub.serves(at(d, 11).on(own), "of the cell")
		sub.mustFence(fenceCall{upTo: 11, cell: ref(d), addresses: own.GetAddresses()})

		stranger := ref(newDelegation(delegatedBase, delegatedEnd))
		for what, u := range map[string]unfenceCall{
			"of a cell, up to central's epoch": {upTo: 5, cell: ref(d), forced: true},
			"of another cell":                  {upTo: 11, cell: stranger, forced: true},
			"of central, up to a cell's epoch": {upTo: 11, letGo: true},
		} {
			sub.expectBlock(u, blockLifted, what)
			sub.expectServed(before, false, "after an Unfence "+what)
			sub.expectServed(own, false, "after an Unfence "+what)
		}
		sub.unfences(unfenceCall{upTo: 5, letGo: true}, "of central's Fence")
		sub.expectServed(before, true, "after central's Unfence")
		sub.expectServed(own, false, "after central's Unfence")
	})

	t.Run("central's late Unfence of a range lifts nothing of the next range under the same assignment", func(t *testing.T) {
		needsAddressFences(t)
		for what, late := range map[string]unfenceCall{"after the host let go": {letGo: true}, "that is forced": {forced: true}} {
			sub, d, first := fenced(t)
			sub.mustFence(fenceCall{upTo: delegatedEnd, ends: ended(d)})
			again := newDelegation(delegatedEnd+1, 30)
			again.AssignmentUid, again.CellUid = d.GetAssignmentUid(), d.GetCellUid()
			sub.give(again)
			second := testHost()
			sub.serves(at(again, delegatedEnd+2).on(second), "of the cell in the next range")
			sub.mustFence(fenceCall{upTo: delegatedEnd + 2, cell: ref(again), addresses: second.GetAddresses(), exclusion: true})

			late.upTo, late.ends = delegatedEnd, ended(d)
			sub.unfences(late, "of the first range, "+what)
			sub.expectServed(first, true, "after the first range's Unfence "+what)
			sub.expectServed(second, false, "after the first range's Unfence "+what)
			sub.serves(at(again, delegatedEnd+3), "of the cell after the first range's Unfence "+what)
			sub.mustFence(fenceCall{upTo: 30, ends: ended(again)})
			sub.unfences(unfenceCall{upTo: 30, ends: ended(again), letGo: true}, "of the next range")
			sub.expectServed(second, true, "after the next range's Unfence")
		}
	})

	t.Run("after its delegation ended a cell lifts its own Fence, and so does central for the range", func(t *testing.T) {
		needsAddressFences(t)
		for what, lift := range map[string]func(*corev1alpha1.Delegation) unfenceCall{
			"by the cell": func(d *corev1alpha1.Delegation) unfenceCall { return unfenceCall{upTo: 11, cell: ref(d), letGo: true} },
			"by central": func(d *corev1alpha1.Delegation) unfenceCall {
				return unfenceCall{upTo: delegatedEnd, ends: ended(d), letGo: true}
			},
		} {
			sub, d, h := fenced(t)
			sub.mustFence(fenceCall{upTo: delegatedEnd, ends: ended(d)})
			next := sub.give(newDelegation(delegatedEnd+1, 30))
			sub.unfences(unfenceCall{upTo: delegatedEnd, letGo: true}, "of central's Fence alone")
			sub.expectServed(h, false, "after central lifted its own Fence alone")
			sub.unfences(lift(d), what)
			sub.expectServed(h, true, "after the end "+what)
			sub.serves(at(next, delegatedEnd+2), "of the next cell")
		}
	})
}
