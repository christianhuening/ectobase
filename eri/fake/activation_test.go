// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package fake_test

import (
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/ectobase/ectobase/eri/fake"
	machinev1alpha1 "github.com/ectobase/ectobase/eri/gen/ectobase/eri/machine/v1alpha1"
)

// The tests advance the guest's clock with synctest, so even the exact
// boundary of the grace period needs no wall-clock wait.
type delayedGuest struct {
	t      *testing.T
	host   *fake.MachineRuntime
	client machinev1alpha1.MachineRuntimeClient
	ref    *machinev1alpha1.MachineRef
	order  uint64
}

func startDelayedGuest(t *testing.T, f *fake.MachineRuntime) *delayedGuest {
	t.Helper()
	f.ActivationDelay = time.Minute
	c := newMachineClient(t, f)
	req := createMachine("a", "m", 1, active, machinev1alpha1.Power_POWER_ON)
	req.Spec.Volumes = []*machinev1alpha1.Volume{{Name: "root", AttachmentId: "boot"}}
	mustCreate(t, c, req)
	return &delayedGuest{t: t, host: f, client: c, ref: req.Ref}
}

func (g *delayedGuest) disk(name, id string) {
	g.t.Helper()
	g.order++
	if _, err := g.client.AttachVolume(g.t.Context(), &machinev1alpha1.AttachVolumeRequest{
		Ref: g.ref, Volume: &machinev1alpha1.Volume{Name: name, AttachmentId: id}, Order: g.order,
	}); err != nil {
		g.t.Fatal(err)
	}
}

func (g *delayedGuest) card(name, id string) {
	g.t.Helper()
	if _, err := g.client.AttachInterface(g.t.Context(), &machinev1alpha1.AttachInterfaceRequest{
		Ref: g.ref, Interface: &machinev1alpha1.Interface{Name: name, AttachmentId: id},
	}); err != nil {
		g.t.Fatal(err)
	}
}

func (g *delayedGuest) machine() *machinev1alpha1.Machine {
	g.t.Helper()
	return getMachine(g.t, g.client, g.ref.GetId())
}

func TestGuestActivationAfterHotPlug(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := startDelayedGuest(t, fake.NewMachineRuntime())
		g.disk("data", "disk")
		time.Sleep(29 * time.Second)
		if got := g.machine().GetVolumeActivation(); len(got) != 0 {
			t.Fatalf("early activation report: %v", got)
		}
		time.Sleep(time.Second)
		if got := g.machine().GetVolumeActivation()["disk"]; got != machinev1alpha1.GuestActivation_GUEST_ACTIVATION_NOT_OBSERVED {
			t.Fatalf("after the grace period: %v", got)
		}
		time.Sleep(30 * time.Second)
		if got := g.machine().GetVolumeActivation()["disk"]; got != machinev1alpha1.GuestActivation_GUEST_ACTIVATION_OBSERVED {
			t.Fatalf("after activation: %v", got)
		}
	})
}

func TestGuestActivationOfAReplacement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := startDelayedGuest(t, fake.NewMachineRuntime())
		g.card("eth0", "first")
		time.Sleep(45 * time.Second)
		if _, err := g.client.DetachInterface(t.Context(), &machinev1alpha1.DetachInterfaceRequest{Ref: g.ref, Name: "eth0", AttachmentId: "first"}); err != nil {
			t.Fatal(err)
		}
		g.card("eth0", "second")
		time.Sleep(16 * time.Second)
		if got := g.machine().GetInterfaceActivation(); len(got) != 0 {
			t.Fatalf("the replacement inherited the first card's report: %v", got)
		}
		time.Sleep(15 * time.Second)
		if got := g.machine().GetInterfaceActivation(); len(got) != 1 || got["second"] != machinev1alpha1.GuestActivation_GUEST_ACTIVATION_NOT_OBSERVED {
			t.Fatalf("replacement card: %v", got)
		}
	})
}

func TestGuestActivationAcrossALiveMove(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first, next := linked(func(f *fake.MachineRuntime) { f.ActivationDelay = time.Second })
		next.ActivationDelay = time.Minute
		source, dest := newMachineClient(t, first), newMachineClient(t, next)
		src := createMachine("src", "m", 1, active, machinev1alpha1.Power_POWER_ON)
		dst := createMachine("dst", "m", 2, target, machinev1alpha1.Power_POWER_ON)
		mustCreate(t, source, src)
		for n := uint64(1); n <= 28; n++ {
			name := fmt.Sprintf("data-%d", n)
			vol := &machinev1alpha1.Volume{Name: name, AttachmentId: "source-" + name}
			if _, err := source.AttachVolume(t.Context(), &machinev1alpha1.AttachVolumeRequest{Ref: src.Ref, Volume: vol, Order: n}); err != nil {
				t.Fatal(err)
			}
			dst.Spec.Volumes = append(dst.Spec.Volumes, &machinev1alpha1.Volume{Name: name, AttachmentId: "target-" + name})
		}
		time.Sleep(31 * time.Second)
		seen := getMachine(t, source, "src").GetVolumeActivation()
		if len(seen) != 28 {
			t.Fatalf("got %d activations, want 28", len(seen))
		}
		for id, got := range seen {
			if got != machinev1alpha1.GuestActivation_GUEST_ACTIVATION_OBSERVED {
				t.Errorf("disk %s: %v", id, got)
			}
		}

		mustCreate(t, dest, dst)
		prep, err := dest.PrepareMigration(t.Context(), &machinev1alpha1.PrepareMigrationRequest{Ref: dst.Ref, AttemptId: "a1"})
		if err != nil {
			t.Fatal(err)
		}
		if result := migrate(t, source, src.Ref, "a1", prep.GetEndpoint()); result.GetPhase() != machinev1alpha1.MigrationPhase_MIGRATION_PHASE_SUCCEEDED {
			t.Fatalf("migration: %v", result.GetPhase())
		}
		if _, err := dest.Promote(t.Context(), &machinev1alpha1.PromoteRequest{Ref: dst.Ref, AttemptId: "a1"}); err != nil {
			t.Fatal(err)
		}
		if _, err := dest.AttachInterface(t.Context(), &machinev1alpha1.AttachInterfaceRequest{
			Ref: dst.Ref, Interface: &machinev1alpha1.Interface{Name: "eth1", AttachmentId: "extra"},
		}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(31 * time.Second)
		m := getMachine(t, dest, "dst")
		if len(m.GetVolumes()) != 28 || len(m.GetVolumeActivation()) != 0 {
			t.Fatalf("expected 28 inherited disks with unknown activation, got %d disks and %v", len(m.GetVolumes()), m.GetVolumeActivation())
		}
		if got := m.GetInterfaceActivation()["extra"]; got != machinev1alpha1.GuestActivation_GUEST_ACTIVATION_NOT_OBSERVED {
			t.Fatalf("card added after the move: %v", got)
		}
	})
}

func TestGuestActivationNeedsAnUnambiguousID(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := startDelayedGuest(t, fake.NewMachineRuntime())
		g.disk("data", "boot")
		g.disk("other", "")
		time.Sleep(31 * time.Second)
		if got := g.machine().GetVolumeActivation(); len(got) != 0 {
			t.Fatalf("cannot tell whose activation: %v", got)
		}
	})
}

func TestGuestActivationAfterAnUncertainHandover(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := startDelayedGuest(t, fake.NewMachineRuntime())
		g.disk("data", "disk")
		time.Sleep(31 * time.Second)
		if got := g.machine().GetVolumeActivation(); len(got) == 0 {
			t.Fatal("no initial report")
		}
		g.host.SetMigrationHook(func(*machinev1alpha1.MachineRef, string) fake.MigrationOutcome {
			return fake.MigrationFailsAfterTransfer
		})
		if !migrate(t, g.client, g.ref, "a1", "fake://target").GetTransferStarted() {
			t.Fatal("the first transfer never started")
		}
		// A later refusal tells us nothing about the first attempt.
		g.host.SetMigrationHook(func(*machinev1alpha1.MachineRef, string) fake.MigrationOutcome {
			return fake.MigrationFails
		})
		if migrate(t, g.client, g.ref, "a2", "fake://target").GetTransferStarted() {
			t.Fatal("the second transfer started")
		}
		list, err := g.client.ListMachines(t.Context(), &machinev1alpha1.ListMachinesRequest{})
		if err != nil || len(list.GetMachines()) != 1 {
			t.Fatalf("list: %d machines, error %v", len(list.GetMachines()), err)
		}
		for _, m := range []*machinev1alpha1.Machine{g.machine(), list.GetMachines()[0]} {
			if got := m.GetVolumeActivation(); len(got) != 0 {
				t.Errorf("the source may have handed its guest over: %v", got)
			}
		}
	})
}

func TestGuestActivationEndsWithTheObservation(t *testing.T) {
	move := func(result fake.MigrationOutcome) func(*delayedGuest) {
		return func(g *delayedGuest) {
			g.host.SetMigrationHook(func(*machinev1alpha1.MachineRef, string) fake.MigrationOutcome { return result })
			migrate(g.t, g.client, g.ref, "one", "fake://target")
		}
	}
	for _, tc := range []struct {
		name   string
		change func(*delayedGuest)
	}{
		{"restart", func(g *delayedGuest) { g.host.Restart() }},
		{"recover another attachment of the same name", func(g *delayedGuest) {
			replacement := &machinev1alpha1.Volume{Name: "data", AttachmentId: "replacement"}
			if !g.host.PlugUnrecorded(g.ref.GetId(), replacement) {
				g.t.Fatal("the machine is gone")
			}
			g.disk("data", "replacement")
		}},
		{"terminate", func(g *delayedGuest) { g.host.SetTerminated(g.ref.GetId(), true) }},
		{"move", move(fake.MigrationNeverFinishes)},
		{"uncertain move", move(fake.MigrationFailsAfterTransfer)},
		{"power cycle", func(g *delayedGuest) {
			for _, p := range []machinev1alpha1.Power{machinev1alpha1.Power_POWER_OFF, machinev1alpha1.Power_POWER_ON} {
				if _, err := g.client.UpdatePower(g.t.Context(), &machinev1alpha1.UpdatePowerRequest{Ref: g.ref, Power: p}); err != nil {
					g.t.Fatal(err)
				}
			}
		}},
		{"detach", func(g *delayedGuest) {
			_, err := g.client.DetachVolume(g.t.Context(), &machinev1alpha1.DetachVolumeRequest{Ref: g.ref, Name: "data", AttachmentId: "disk", Order: g.order + 1})
			if status.Code(err) != codes.Unavailable {
				g.t.Fatalf("detach while the guest holds the disk: %v", err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := fake.NewMachineRuntime()
				f.NeverEject = true
				g := startDelayedGuest(t, f)
				g.disk("data", "disk")
				time.Sleep(31 * time.Second)
				if got := g.machine().GetVolumeActivation(); len(got) == 0 {
					t.Fatal("no initial report")
				}
				tc.change(g)
				if got := g.machine().GetVolumeActivation(); len(got) != 0 {
					t.Fatalf("stale activation report: %v", got)
				}
			})
		})
	}
}

func TestGuestActivationOfDiskAndCard(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := startDelayedGuest(t, fake.NewMachineRuntime())
		g.disk("data", "disk")
		time.Sleep(10 * time.Second)
		g.card("data", "card")
		time.Sleep(20 * time.Second)
		g.disk("data", "disk")
		g.card("data", "card")
		time.Sleep(30 * time.Second)
		// The first add of each counts, even when Create and Attach repeat.
		again, err := g.client.CreateMachine(t.Context(), createMachine("a", "m", 1, active, machinev1alpha1.Power_POWER_OFF))
		if err != nil {
			t.Fatal(err)
		}
		list, err := g.client.ListMachines(t.Context(), &machinev1alpha1.ListMachinesRequest{})
		if err != nil || len(list.GetMachines()) != 1 {
			t.Fatalf("list: %d machines, error %v", len(list.GetMachines()), err)
		}
		for _, m := range []*machinev1alpha1.Machine{again.GetMachine(), list.GetMachines()[0], g.machine()} {
			if v := m.GetVolumeActivation(); len(v) != 1 || v["disk"] != machinev1alpha1.GuestActivation_GUEST_ACTIVATION_OBSERVED {
				t.Fatalf("volume activations: %v", v)
			}
			if i := m.GetInterfaceActivation(); len(i) != 1 || i["card"] != machinev1alpha1.GuestActivation_GUEST_ACTIVATION_NOT_OBSERVED {
				t.Fatalf("interface activations: %v", i)
			}
		}
		time.Sleep(10 * time.Second)
		if got := g.machine().GetInterfaceActivation()["card"]; got != machinev1alpha1.GuestActivation_GUEST_ACTIVATION_OBSERVED {
			t.Fatalf("repeating the attach delayed the card's activation: %v", got)
		}
	})
}
