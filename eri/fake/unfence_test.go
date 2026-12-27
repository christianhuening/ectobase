// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package fake_test

import (
	"strings"
	"testing"

	"github.com/ectobase/ectobase/eri/fake"
	volumeruntimev1alpha1 "github.com/ectobase/ectobase/eri/gen/ectobase/eri/volumeruntime/v1alpha1"
)

const (
	stands       = volumeruntimev1alpha1.FenceBlock_FENCE_BLOCK_STANDS
	endsByItself = volumeruntimev1alpha1.FenceBlock_FENCE_BLOCK_ENDS_BY_ITSELF
	lifted       = volumeruntimev1alpha1.FenceBlock_FENCE_BLOCK_LIFTED
)

// lose fences the attachment a, whose host is lost, as the cell does.
func (w *releaseWorld) lose(a attachment) {
	w.t.Helper()
	w.must("Fence", func() error {
		_, err := w.runtime.Fence(w.t.Context(), &volumeruntimev1alpha1.FenceRequest{VolumeId: a.volume, UpToEpoch: a.epoch, Reason: "HostLost",
			HostAddresses: []string{addressOf(a.host)}, HostExclusionRequired: true, Delegation: cellOf(a.volume)})
		return err
	})
	if w.writes(a) {
		w.t.Fatalf("attachment %s can write after its Fence", a.id)
	}
}

func (w *releaseWorld) unfence(a attachment, letGo, forced bool, want volumeruntimev1alpha1.FenceBlock) {
	w.t.Helper()
	resp, err := w.runtime.Unfence(w.t.Context(), &volumeruntimev1alpha1.UnfenceRequest{VolumeId: a.volume, UpToEpoch: a.epoch, HostLetGo: letGo, Forced: forced, Delegation: cellOf(a.volume)})
	if err != nil {
		w.t.Fatal(err)
	}
	if resp.GetBlock() != want || (resp.GetMessage() == "") != (want == lifted) {
		w.t.Fatalf("Unfence, let go %v, forced %v: %v (%q), want %v", letGo, forced, resp.GetBlock(), resp.GetMessage(), want)
	}
}

// TestUnfenceOfALostHost: what an Unfence means for a client that still runs on the
// lost host. A backend that blocks by address, and one that excludes each client, both
// let it write again once the operator forces the end: then there are two writers.
func TestUnfenceOfALostHost(t *testing.T) {
	for name, by := range map[string]struct {
		configure func(*releaseWorld)
		left      volumeruntimev1alpha1.FenceBlock
	}{
		"blocked by address":   {func(w *releaseWorld) { w.backend.BlockByAddress() }, stands},
		"each client excluded": {func(w *releaseWorld) { w.backend.ExcludeWithoutAddresses() }, endsByItself},
	} {
		t.Run(name, func(t *testing.T) {
			onBothBackends(t, func(t *testing.T, w *releaseWorld, needsStatements bool) {
				if !needsStatements && by.left == endsByItself {
					t.Skip("this backend ends its clients at once, and keeps nothing against them")
				}
				by.configure(w)
				contested := func(when string, want int) {
					t.Helper()
					if got := w.backend.Held().Contested; len(got) != want {
						t.Fatalf("%s: contested %q, want %d", when, got, want)
					}
				}

				w.volume("returned")
				old := w.attach("returned", "a", 11, modeActive)
				w.lose(old)
				w.unfence(old, false, false, by.left)
				w.attach("returned", "b", 12, modeActive)
				w.letsGo(old)
				w.unfence(old, true, false, lifted)
				w.unfence(old, false, false, lifted)
				w.lose(old) // late: it blocks nothing again
				w.unfence(old, false, false, lifted)
				contested("the host let go", 0)

				w.volume("forced")
				old = w.attach("forced", "a", 11, modeActive)
				w.lose(old)
				w.attach("forced", "b", 12, modeActive)
				contested("the old host runs on, cut off", 0)
				w.unfence(old, false, true, lifted)
				contested("the old host runs on, and the operator forced the end", 1)
			})
		})
	}
}

// TestUnfenceForcedBeforeTheFence: an epoch that the operator forced the end of, before
// anybody was cut off, holds up no later holder.
func TestUnfenceForcedBeforeTheFence(t *testing.T) {
	onBothBackends(t, func(t *testing.T, w *releaseWorld, needsStatements bool) {
		w.backend.BlockByAddress()
		w.volume("vol")
		old := w.attach("vol", "a", 11, modeActive)
		w.unfence(old, true, false, stands)
		w.unfence(old, false, true, lifted)
		next := attachment{id: attachmentOf("vol", 12), volume: "vol", host: "b", epoch: 12, mode: modeActive, revision: 1, generation: w.generations["b"]}
		if err := w.publish(next); err != nil {
			t.Fatal(err)
		}
		if _, err := w.authorize(next); err != nil {
			t.Fatal(err)
		}
		if h := w.backend.Held(); len(h.Blocks) > 0 {
			t.Errorf("blocks %q", h.Blocks)
		}
		if !w.writes(old) {
			t.Error("a forced end cut off the old client, which only a Fence does")
		}
	})
}

// TestEndExclusions: a backend that found the clients gone by itself has nothing left.
func TestEndExclusions(t *testing.T) {
	onBothBackends(t, func(t *testing.T, w *releaseWorld, needsStatements bool) {
		w.backend.ExcludeWithoutAddresses()
		w.volume("vol")
		old := w.attach("vol", "a", 11, modeActive)
		w.lose(old)
		w.backend.EndExclusions("vol")
		w.unfence(old, false, false, lifted)
		if h := w.backend.Held(); len(h.Blocks) > 0 {
			t.Errorf("blocks %q", h.Blocks)
		}
	})
}

// TestBlockOfFence: a client is marked for as long as its Fence has to be lifted. The Fence
// of a takeover never has.
func TestBlockOfFence(t *testing.T) {
	onBothBackends(t, func(t *testing.T, w *releaseWorld, needsStatements bool) {
		if !needsStatements {
			t.Skip("this backend ends its clients at once, and keeps nothing against them")
		}
		w.backend.ExcludeWithoutAddresses()
		marked := func(when string, want bool) {
			t.Helper()
			if h := w.backend.Held(); len(h.Blocks) != 1 || strings.HasSuffix(h.Blocks[0], fake.BlockOfFence) != want {
				t.Fatalf("%s: blocks %q, want one, marked %v", when, h.Blocks, want)
			}
		}
		w.volume("lost")
		lost := w.attach("lost", "a", 11, modeActive)
		w.lose(lost)
		marked("fenced", true)
		w.unfence(lost, false, false, endsByItself)
		marked("asked for its end", false)
		w.unfence(lost, true, false, lifted)

		w.volume("moved")
		w.attach("moved", "b", 11, modeActive)
		w.must("Fence", func() error {
			_, err := w.runtime.Fence(t.Context(), &volumeruntimev1alpha1.FenceRequest{VolumeId: "moved", UpToEpoch: 11, Reason: "LiveHandover", Delegation: cellOf("moved")})
			return err
		})
		marked("taken over", false)
	})
}
