// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package fake_test

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/ectobase/ectobase/eri/capability"
	"github.com/ectobase/ectobase/eri/conformance"
	"github.com/ectobase/ectobase/eri/eristatus"
	"github.com/ectobase/ectobase/eri/fake"
	identityv1alpha1 "github.com/ectobase/ectobase/eri/gen/ectobase/eri/identity/v1alpha1"
	machinev1alpha1 "github.com/ectobase/ectobase/eri/gen/ectobase/eri/machine/v1alpha1"
)

// consoleSpec is a fixture's ConsoleSpec: each guest of a fake echoes.
func consoleSpec(*testing.T) *machinev1alpha1.MachineSpec {
	return &machinev1alpha1.MachineSpec{Resources: &machinev1alpha1.Resources{CpuMillis: 500}, Hostname: "console"}
}

// A fixture can supply a name even when one host does not support it.
type withoutHostname struct{ *fake.MachineRuntime }

func (f withoutHostname) CreateMachine(ctx context.Context, req *machinev1alpha1.CreateMachineRequest) (*machinev1alpha1.CreateMachineResponse, error) {
	if req.GetSpec().GetHostname() != "" {
		return nil, status.Error(codes.InvalidArgument, "a hostname reached a host without support")
	}
	return f.MachineRuntime.CreateMachine(ctx, req)
}

func (f withoutHostname) serve(t *testing.T) conformance.Dialer {
	f.SetCapability(capability.GuestHostname, "")
	return dialer(fake.Serve(t, func(s *grpc.Server) {
		identityv1alpha1.RegisterIdentityServer(s, &f.Identity)
		machinev1alpha1.RegisterMachineRuntimeServer(s, f)
	}))
}

// withoutConsole is a runtime that has none.
type withoutConsole struct{ *fake.MachineRuntime }

func (withoutConsole) Console(grpc.BidiStreamingServer[machinev1alpha1.ConsoleRequest, machinev1alpha1.ConsoleResponse]) error {
	return status.Error(codes.Unimplemented, "no console")
}

// TestMachineRuntimeConformanceWithoutConsole: a runtime need not have a console.
func TestMachineRuntimeConformanceWithoutConsole(t *testing.T) {
	serve := func() conformance.Dialer {
		f := fake.NewMachineRuntime()
		return dialer(fake.Serve(t, func(s *grpc.Server) {
			identityv1alpha1.RegisterIdentityServer(s, &f.Identity)
			machinev1alpha1.RegisterMachineRuntimeServer(s, withoutConsole{f})
		}))
	}
	conformance.MachineRuntime(t, conformance.MachineFixture{Source: serve(), Target: serve(), ConsoleSpec: consoleSpec})
}

// openConsole opens a console session, and returns once it is open.
func openConsole(t *testing.T, c machinev1alpha1.MachineRuntimeClient, ref *machinev1alpha1.MachineRef) (machinev1alpha1.MachineRuntime_ConsoleClient, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	stream, err := c.Console(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// EOF: the call ended already, and Recv has its status.
	if err := stream.Send(&machinev1alpha1.ConsoleRequest{Input: &machinev1alpha1.ConsoleRequest_Start{Start: &machinev1alpha1.ConsoleStart{Ref: ref}}}); err != nil && !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	if md, err := stream.Header(); err != nil || md == nil {
		_, err := stream.Recv()
		return nil, err
	}
	return stream, nil
}

func typeInto(stream machinev1alpha1.MachineRuntime_ConsoleClient, s string) error {
	return stream.Send(&machinev1alpha1.ConsoleRequest{Input: &machinev1alpha1.ConsoleRequest_Stdin{Stdin: []byte(s)}})
}

// echoed types s and waits for its echo.
func echoed(t *testing.T, stream machinev1alpha1.MachineRuntime_ConsoleClient, s string) {
	t.Helper()
	if err := typeInto(stream, s); err != nil {
		t.Fatal(err)
	}
	out, err := stream.Recv()
	if err != nil || string(out.GetStdout()) != s {
		t.Fatalf("the console echoed %q, %v; want %q", out.GetStdout(), err, s)
	}
}

func TestMachineRuntimeConsole(t *testing.T) {
	c := newMachineClient(t, nil)
	req := createMachine("a", "m", 1, active, machinev1alpha1.Power_POWER_ON)
	mustCreate(t, c, req)
	stream, err := openConsole(t, c, req.GetRef())
	if err != nil {
		t.Fatal(err)
	}
	echoed(t, stream, "hello")
	echoed(t, stream, "world")
	if err := stream.CloseSend(); err != nil {
		t.Fatal(err)
	}
	if _, err := stream.Recv(); !errors.Is(err, io.EOF) {
		t.Fatalf("after CloseSend: got %v, want EOF", err)
	}
	if _, err := openConsole(t, c, &machinev1alpha1.MachineRef{Id: "a", MachineId: "m", Epoch: 2}); eristatus.Reason(err) != eristatus.ReasonConflict {
		t.Fatalf("Console of the machine at another epoch: got %v, want CONFLICT", err)
	}
}

// TestConsoleFollowsTheEpoch: a console session, and its input, ends with the
// epoch of its machine and not before, whatever a migration comes to.
func TestConsoleFollowsTheEpoch(t *testing.T) {
	for name, tc := range map[string]struct {
		outcome fake.MigrationOutcome
		// after comes once the migration to endpoint, if any, was started.
		after func(t *testing.T, c machinev1alpha1.MachineRuntimeClient, ref *machinev1alpha1.MachineRef)
		local bool // no migration
		stays bool
	}{
		"a newer epoch": {local: true, after: func(t *testing.T, c machinev1alpha1.MachineRuntimeClient, _ *machinev1alpha1.MachineRef) {
			mustCreate(t, c, createMachine("b", "m", 2, active, machinev1alpha1.Power_POWER_ON))
		}},
		"a target of this host is there": {local: true, stays: true, after: func(t *testing.T, c machinev1alpha1.MachineRuntimeClient, _ *machinev1alpha1.MachineRef) {
			mustCreate(t, c, createMachine("b", "m", 2, target, machinev1alpha1.Power_POWER_ON))
		}},
		"a target of this host is promoted": {local: true, after: func(t *testing.T, c machinev1alpha1.MachineRuntimeClient, _ *machinev1alpha1.MachineRef) {
			req := createMachine("b", "m", 2, target, machinev1alpha1.Power_POWER_ON)
			mustCreate(t, c, req)
			if _, err := c.Promote(t.Context(), &machinev1alpha1.PromoteRequest{Ref: req.GetRef()}); err != nil {
				t.Fatal(err)
			}
		}},
		"a migration SUCCEEDED":                   {outcome: fake.MigrationSucceeds},
		"a migration FAILED with its transfer":    {outcome: fake.MigrationFailsAfterTransfer},
		"a migration FAILED without its transfer": {outcome: fake.MigrationFails, stays: true},
		"a migration is RUNNING":                  {outcome: fake.MigrationNeverFinishes, stays: true},
		"a migration was CANCELLED": {outcome: fake.MigrationNeverFinishes, stays: true, after: func(t *testing.T, c machinev1alpha1.MachineRuntimeClient, ref *machinev1alpha1.MachineRef) {
			resp, err := c.CancelMigration(t.Context(), &machinev1alpha1.CancelMigrationRequest{Ref: ref, AttemptId: "a1", TargetEndpoint: "fake://dst"})
			if err != nil || resp.GetMigration().GetPhase() != machinev1alpha1.MigrationPhase_MIGRATION_PHASE_CANCELLED {
				t.Fatalf("CancelMigration = %v, %v; want CANCELLED", resp, err)
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			f := fake.NewMachineRuntime()
			f.MigrationHook = func(*machinev1alpha1.MachineRef, string) fake.MigrationOutcome { return tc.outcome }
			c := newMachineClient(t, f)
			req := createMachine("a", "m", 1, active, machinev1alpha1.Power_POWER_ON)
			mustCreate(t, c, req)
			stream, err := openConsole(t, c, req.GetRef())
			if err != nil {
				t.Fatal(err)
			}
			echoed(t, stream, "before")
			if !tc.local {
				migrate(t, c, req.GetRef(), "a1", "fake://dst")
			}
			if tc.after != nil {
				tc.after(t, c, req.GetRef())
			}
			if tc.stays {
				echoed(t, stream, "after")
				return
			}
			staleConsole(t, f, c, stream, req.GetRef())
		})
	}
}

// staleConsole checks that the session of machine ref ended with STALE_EPOCH,
// that no input reaches its guest any more, and that a new one is refused. The
// guest got "before" until now.
func staleConsole(t *testing.T, f *fake.MachineRuntime, c machinev1alpha1.MachineRuntimeClient, stream machinev1alpha1.MachineRuntime_ConsoleClient, ref *machinev1alpha1.MachineRef) {
	t.Helper()
	_ = typeInto(stream, "after") // it may have ended already
	if _, err := stream.Recv(); eristatus.Reason(err) != eristatus.ReasonStaleEpoch {
		t.Fatalf("the session ended with %v, want STALE_EPOCH", err)
	}
	if _, err := openConsole(t, c, ref); eristatus.Reason(err) != eristatus.ReasonStaleEpoch {
		t.Fatalf("a new session: %v, want STALE_EPOCH", err)
	}
	if got := f.Typed(ref.GetId()); got != "before" {
		t.Fatalf("the guest got %q, want nothing after the end of its epoch", got)
	}
}

// TestConsoleEndsWhenTheAcknowledgementIsLost: the target has the guest, and the
// source does not know it yet.
func TestConsoleEndsWhenTheAcknowledgementIsLost(t *testing.T) {
	link := fake.NewMigrationLink()
	f, dstHost := fake.NewMachineRuntime(), fake.NewMachineRuntime()
	f.Link(link)
	dstHost.Link(link)
	c, dst := newMachineClient(t, f), newMachineClient(t, dstHost)
	src, dstReq := createMachine("a", "m", 1, active, machinev1alpha1.Power_POWER_ON), createMachine("b", "m", 2, target, machinev1alpha1.Power_POWER_ON)
	mustCreate(t, c, src)
	mustCreate(t, dst, dstReq)
	prep, err := dst.PrepareMigration(t.Context(), &machinev1alpha1.PrepareMigrationRequest{Ref: dstReq.GetRef(), AttemptId: "a1"})
	if err != nil {
		t.Fatal(err)
	}
	stream, err := openConsole(t, c, src.GetRef())
	if err != nil {
		t.Fatal(err)
	}
	echoed(t, stream, "before")
	link.HoldAck("a1")
	if got := migrate(t, c, src.GetRef(), "a1", prep.GetEndpoint()).GetPhase(); got != machinev1alpha1.MigrationPhase_MIGRATION_PHASE_RUNNING {
		t.Fatalf("the migration is %v, want RUNNING", got)
	}
	staleConsole(t, f, c, stream, src.GetRef())
}

// TestConsoleOfAMachineThatIsOff: no guest, no input.
func TestConsoleOfAMachineThatIsOff(t *testing.T) {
	f := fake.NewMachineRuntime()
	f.StateDelay = 50 * time.Millisecond
	c := newMachineClient(t, f)
	req := createMachine("a", "m", 1, active, machinev1alpha1.Power_POWER_OFF)
	mustCreate(t, c, req)
	stream, err := openConsole(t, c, req.GetRef())
	if err != nil {
		t.Fatal(err)
	}
	if err := typeInto(stream, "off"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * f.StateDelay)
	if got := f.Typed("a"); got != "" {
		t.Fatalf("a machine that is off got %q", got)
	}
}

// TestConsoleOfACallerThatDoesNotRead: the guest gets all of the input though
// nobody takes what it prints, and the newest of that stays.
func TestConsoleOfACallerThatDoesNotRead(t *testing.T) {
	f := fake.NewMachineRuntime()
	c := newMachineClient(t, f)
	req := createMachine("a", "m", 1, active, machinev1alpha1.Power_POWER_ON)
	mustCreate(t, c, req)
	stream, err := openConsole(t, c, req.GetRef())
	if err != nil {
		t.Fatal(err)
	}
	const size, piece = 4 << 20, 16 << 10
	go func() {
		for range size/piece - 1 {
			_ = typeInto(stream, strings.Repeat("x", piece))
		}
		_ = typeInto(stream, strings.Repeat("x", piece-7)+"THE END")
	}()
	for deadline := time.Now().Add(10 * time.Second); len(f.Typed("a")) < size; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the guest got %d bytes of %d", len(f.Typed("a")), size)
		}
	}
	for out := ""; !strings.HasSuffix(out, "THE END"); {
		resp, err := stream.Recv()
		if err != nil {
			t.Fatal(err)
		}
		out = out[max(0, len(out)-10):] + string(resp.GetStdout())
	}
}
