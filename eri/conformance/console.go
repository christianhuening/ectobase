// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package conformance

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/proto"

	"github.com/ectobase/ectobase/eri/eristatus"
	machinev1alpha1 "github.com/ectobase/ectobase/eri/gen/ectobase/eri/machine/v1alpha1"
)

// unreadInput is what the row with a caller that does not read types: more than
// what gRPC, and any reasonable buffer of a provider, keep for that caller.
const unreadInput = 768 << 10

// consoleRows check the rules of MachineRuntime.Console. A runtime without a
// console answers UNIMPLEMENTED, and the rows are skipped then. Rows that need a
// guest that answers are skipped without ConsoleSpec.
//
// Not here, as no fixture can cause it: a machine that starts again in place, a
// transfer that is still under way, and a migration that FAILED with
// transfer_started.
func (s *machineSuite) consoleRows(t *testing.T) {
	has := true
	ok := t.Run("a runtime has a console, or answers UNIMPLEMENTED", func(t *testing.T) {
		_, err := s.openConsole(t, s.f.Source, s.consoleMachine(t, machinev1alpha1.Power_POWER_ON).GetRef())
		if has = !isUnimplemented(err); has {
			expectOK(t, err, "Console")
		}
	})
	if !ok || !has {
		return
	}

	t.Run("the headers of a console session arrive though the guest is silent, and a refused one has none", func(t *testing.T) {
		off := s.consoleMachine(t, machinev1alpha1.Power_POWER_OFF)
		s.console(t, s.f.Source, off)
		// A refused session with headers would count as open.
		_, err := s.openConsole(t, s.f.Source, machineRef(unique("m"), unique("machine"), 1))
		expectCode(t, err, codes.NotFound, "Console of an unknown machine")
	})

	t.Run("a console session carries raw bytes", func(t *testing.T) {
		con := s.console(t, s.f.Source, s.answering(t))
		con.answers(t)
		var all []byte
		for b := range 256 {
			all = append(all, byte(b))
		}
		con.send(t, all)
		eventually(t, s.tm, "every byte value back from the guest, as it was typed", func() error {
			if out := con.output(); !bytes.Contains(out, all) {
				return fmt.Errorf("got %q", out)
			}
			return nil
		})
	})

	t.Run("a second console session takes over, and the first ends with CONSOLE_TAKEN_OVER", func(t *testing.T) {
		req := s.consoleMachine(t, machinev1alpha1.Power_POWER_ON)
		one := s.console(t, s.f.Source, req)
		two := s.console(t, s.f.Source, req)
		expectReason(t, one.wait(t), eristatus.ReasonConsoleTakenOver, "the first session")
		s.stillOpen(t, s.f.Source, req, two, "the second session")
	})

	t.Run("no input of the first console session reaches the guest once the second one is open", func(t *testing.T) {
		req := s.answering(t)
		one := s.console(t, s.f.Source, req)
		one.answers(t)
		for range 5 {
			two := s.console(t, s.f.Source, req)
			late := unique("late")
			_ = one.stream.Send(stdin([]byte(late))) // it may have ended already
			two.answers(t)
			expectReason(t, one.wait(t), eristatus.ReasonConsoleTakenOver, "the first session")
			two.answers(t)
			if bytes.Contains(two.output(), []byte(late)) {
				t.Fatalf("the guest got input of the first session after the second one was open:\n%q", two.output())
			}
			one = two
		}
	})

	t.Run("a console session stays while the machine is off, and when it is on again", func(t *testing.T) {
		req := s.consoleMachine(t, machinev1alpha1.Power_POWER_ON)
		c := s.source(t)
		s.eventuallyMachine(t, c, req, "the machine", running)
		con := s.console(t, s.f.Source, req)
		_, err := c.UpdatePower(t.Context(), &machinev1alpha1.UpdatePowerRequest{Ref: req.GetRef(), Power: machinev1alpha1.Power_POWER_OFF})
		expectOK(t, err, "UpdatePower POWER_OFF")
		s.eventuallyMachine(t, c, req, "the machine after POWER_OFF", stopped)
		_, err = c.UpdatePower(t.Context(), &machinev1alpha1.UpdatePowerRequest{Ref: req.GetRef(), Power: machinev1alpha1.Power_POWER_ON})
		expectOK(t, err, "UpdatePower POWER_ON")
		s.eventuallyMachine(t, c, req, "the machine after POWER_ON", running)
		if s.f.ConsoleSpec != nil {
			con.answers(t)
		}
		s.stillOpen(t, s.f.Source, req, con, "the session after a power cycle")
	})

	t.Run("DeleteMachine ends the console session with NOT_FOUND", func(t *testing.T) {
		req := s.consoleMachine(t, machinev1alpha1.Power_POWER_ON)
		con := s.console(t, s.f.Source, req)
		_, err := s.source(t).DeleteMachine(t.Context(), &machinev1alpha1.DeleteMachineRequest{Ref: req.GetRef()})
		expectOK(t, err, "DeleteMachine")
		expectCode(t, con.wait(t), codes.NotFound, "the session of a deleted machine")
	})

	t.Run("a newer epoch ends the console session with STALE_EPOCH, and a new one is refused", func(t *testing.T) {
		req := s.consoleMachine(t, machinev1alpha1.Power_POWER_ON)
		con := s.console(t, s.f.Source, req)
		_, err := s.create(t, s.source(t), s.createReq(t, unique("m"), req.GetRef().GetMachineId(), 2, active))
		expectOK(t, err, "CreateMachine at epoch 2")
		expectReason(t, con.wait(t), eristatus.ReasonStaleEpoch, "the session of the superseded machine")
		_, err = s.openConsole(t, s.f.Source, req.GetRef())
		expectReason(t, err, eristatus.ReasonStaleEpoch, "Console of the superseded machine")
	})

	t.Run("the console session of a source survives a cancelled migration, and ends with STALE_EPOCH once one SUCCEEDED", func(t *testing.T) {
		m, attempt := s.prepared(t), unique("attempt")
		con := s.console(t, s.f.Source, m.src)
		_, err := s.migrate(t, m.source, attemptReq(m, attempt))
		expectOK(t, err, "Migrate")
		_, err = s.cancelAttempt(t, m.source, m.src.GetRef(), attempt, m.endpoint)
		expectOK(t, err, "CancelMigration")
		if final := s.waitAttempt(t, m, attempt); final == phaseCancelled {
			con = s.stillOpen(t, s.f.Source, m.src, con, "the session after a cancelled migration")
			// The cancelled transfer may have torn down the target's receiver.
			m.attempt = unique("attempt")
			prep, err := m.target.PrepareMigration(t.Context(), &machinev1alpha1.PrepareMigrationRequest{Ref: m.dst.GetRef(), AttemptId: m.attempt})
			expectOK(t, err, "PrepareMigration again")
			m.endpoint = prep.GetEndpoint()
			_, err = s.migrate(t, m.source, attemptReq(m, m.attempt))
			expectOK(t, err, "Migrate again")
			if final := s.waitAttempt(t, m, m.attempt); final != phaseSucceeded {
				t.Fatalf("the migration ended %v, want SUCCEEDED", final)
			}
		}
		// It does not wait for the Promote, which the source is not told of.
		expectReason(t, con.wait(t), eristatus.ReasonStaleEpoch, "the session of the source")
		_, err = s.openConsole(t, s.f.Source, m.src.GetRef())
		expectReason(t, err, eristatus.ReasonStaleEpoch, "Console of the source")
	})

	t.Run("the console session of a source survives a migration that FAILED before its transfer started", func(t *testing.T) {
		if s.f.HoldRequest == nil {
			t.Skip("the fixture has no HoldRequest")
		}
		m, attempt := s.prepared(t), unique("attempt")
		id := m.src.GetRef().GetId()
		con := s.console(t, s.f.Source, m.src)
		s.f.HoldRequest(t, id, true)
		release := sync.OnceFunc(func() { s.f.HoldRequest(t, id, false) })
		t.Cleanup(release)
		_, err := s.migrate(t, m.source, attemptReq(m, attempt))
		expectOK(t, err, "Migrate")
		if st := s.waitMigration(t, m.source, m.src); st.GetPhase() != phaseFailed || st.GetTransferStarted() {
			t.Fatalf("the migration ended %v, transfer started %v; want FAILED before the transfer started", st.GetPhase(), st.GetTransferStarted())
		}
		s.stillOpen(t, s.f.Source, m.src, con, "the session after a failed migration")
		release()
	})

	t.Run("a migration target has no console before its Promote", func(t *testing.T) {
		m := s.prepared(t)
		refused := func(when string) {
			t.Helper()
			_, err := s.openConsole(t, s.f.Target, m.dst.GetRef())
			expectCode(t, err, codes.FailedPrecondition, "Console of a target "+when)
			if r := eristatus.Reason(err); r != "" {
				t.Fatalf("Console of a target %s has the reason %s, want none", when, r)
			}
		}
		refused("that is prepared")
		_, err := s.migrate(t, m.source, attemptReq(m, m.attempt))
		expectOK(t, err, "Migrate")
		if final := s.waitAttempt(t, m, m.attempt); final != phaseSucceeded {
			t.Fatalf("the migration ended %v, want SUCCEEDED", final)
		}
		refused("whose source SUCCEEDED")
		s.finishMigration(t, m)
		s.console(t, s.f.Target, m.dst)
	})

	t.Run("a caller that does not read the console does not hold up the guest", func(t *testing.T) {
		req := s.answering(t)
		con := s.console(t, s.f.Source, req)
		con.answers(t)
		// A new session: nobody reads from this one.
		stream, err := s.openConsole(t, s.f.Source, req.GetRef())
		expectOK(t, err, "Console")
		const pieces = unreadInput / 4096
		typed := make(chan error, pieces)
		go func() {
			for range pieces {
				typed <- stream.Send(stdin(bytes.Repeat([]byte("x"), 4096)))
			}
		}()
		for i := range pieces {
			select {
			case err := <-typed:
				expectOK(t, err, "typing without reading")
			case <-time.After(s.tm.eventually):
				t.Fatalf("after %d bytes the guest took no more for %v, while nobody read what it printed", i*4096, s.tm.eventually)
			}
		}
		// The session goes on once the caller reads again.
		s.read(stream).answers(t)
	})

	t.Run("a restart of the provider ends the console session, and leaves the machine alone", func(t *testing.T) {
		if s.f.Restart == nil {
			t.Skip("the fixture has no Restart")
		}
		req := s.consoleMachine(t, machinev1alpha1.Power_POWER_ON)
		s.eventuallyMachine(t, s.source(t), req, "the machine", running)
		con := s.console(t, s.f.Source, req)
		s.f.Restart(t)
		expectCode(t, con.wait(t), codes.Unavailable, "the session after a restart")
		s.eventuallyMachine(t, s.source(t), req, "the machine after a restart", running)
		s.console(t, s.f.Source, req)
	})
}

// consoleMachine creates an ACTIVE machine on Source, of ConsoleSpec if the
// fixture has one.
func (s *machineSuite) consoleMachine(t *testing.T, power machinev1alpha1.Power) *machinev1alpha1.CreateMachineRequest {
	t.Helper()
	newSpec := s.f.ConsoleSpec
	if newSpec == nil {
		newSpec = s.f.NewSpec
	}
	req := s.request(t, machineRef(unique("m"), unique("machine"), 1), active, newSpec)
	req.Spec.Power = power
	_, err := s.create(t, s.source(t), req)
	expectOK(t, err, "CreateMachine")
	return req
}

// answering creates a machine that runs and whose guest answers, or skips the
// row.
func (s *machineSuite) answering(t *testing.T) *machinev1alpha1.CreateMachineRequest {
	t.Helper()
	if s.f.ConsoleSpec == nil {
		t.Skip("the fixture has no ConsoleSpec")
	}
	req := s.consoleMachine(t, machinev1alpha1.Power_POWER_ON)
	s.eventuallyMachine(t, s.source(t), req, "the machine", running)
	return req
}

func stdin(data []byte) *machinev1alpha1.ConsoleRequest {
	return &machinev1alpha1.ConsoleRequest{Input: &machinev1alpha1.ConsoleRequest_Stdin{Stdin: data}}
}

// openConsole opens a console session of the machine ref names, and returns once
// it is open (its headers came) or refused. A session lasts longer than another
// call may take.
func (s *machineSuite) openConsole(t *testing.T, dial Dialer, ref *machinev1alpha1.MachineRef) (machinev1alpha1.MachineRuntime_ConsoleClient, error) {
	t.Helper()
	c := machinev1alpha1.NewMachineRuntimeClient(connect(t, dial, s.tm.call+3*s.tm.eventually+2*s.tm.migration))
	stream, err := c.Console(t.Context())
	expectOK(t, err, "Console")
	// EOF: the call ended already, and Recv has its status.
	if err := stream.Send(&machinev1alpha1.ConsoleRequest{Input: &machinev1alpha1.ConsoleRequest_Start{
		Start: &machinev1alpha1.ConsoleStart{Ref: proto.CloneOf(ref)}}}); err != nil && !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	opened, refused := make(chan struct{}), make(chan error, 1)
	go func() {
		// No headers and no error: the call ended, and Recv has its status.
		if md, err := stream.Header(); err == nil && md != nil {
			close(opened)
			return
		}
		_, err := stream.Recv()
		if err == nil {
			err = fmt.Errorf("output, but no headers")
		}
		refused <- err
	}()
	select {
	case <-opened:
		return stream, nil
	case err := <-refused:
		return nil, err
	case <-time.After(s.tm.call):
		t.Fatalf("Console: neither headers nor an answer within %v", s.tm.call)
		return nil, nil
	}
}

// consoleSession is an open console session whose output is read.
type consoleSession struct {
	stream machinev1alpha1.MachineRuntime_ConsoleClient
	tm     timing
	ended  chan error
	mu     sync.Mutex
	out    []byte
}

// console opens a console session of the machine req created.
func (s *machineSuite) console(t *testing.T, dial Dialer, req *machinev1alpha1.CreateMachineRequest) *consoleSession {
	t.Helper()
	stream, err := s.openConsole(t, dial, req.GetRef())
	expectOK(t, err, "Console")
	return s.read(stream)
}

// read reads the output of an open session from here on.
func (s *machineSuite) read(stream machinev1alpha1.MachineRuntime_ConsoleClient) *consoleSession {
	c := &consoleSession{stream: stream, tm: s.tm, ended: make(chan error, 1)}
	go func() {
		for {
			resp, err := stream.Recv()
			if err != nil {
				c.ended <- err
				return
			}
			c.mu.Lock()
			c.out = append(c.out, resp.GetStdout()...)
			c.mu.Unlock()
		}
	}()
	return c
}

func (c *consoleSession) output() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return bytes.Clone(c.out)
}

func (c *consoleSession) send(t *testing.T, data []byte) {
	t.Helper()
	expectOK(t, c.stream.Send(stdin(data)), "typing")
}

// wait returns what the session ended with.
func (c *consoleSession) wait(t *testing.T) error {
	t.Helper()
	select {
	case err := <-c.ended:
		return err
	case <-time.After(c.tm.eventually):
		t.Fatalf("the console session did not end within %v", c.tm.eventually)
		return nil
	}
}

// answers waits until the guest sends back what is typed. A guest that boots
// drops input, so it types more than once. The control byte tells the guest from
// a terminal that echoes, which shows it as ^A.
func (c *consoleSession) answers(t *testing.T) {
	t.Helper()
	eventually(t, c.tm, "an answer of the guest", func() error {
		probe := append([]byte(unique("probe")), 1)
		c.send(t, probe)
		for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			if bytes.Contains(c.output(), probe) {
				return nil
			}
		}
		out := c.output()
		return fmt.Errorf("the last output is %q", out[max(0, len(out)-500):])
	})
}

// stillOpen checks that con, a session of the machine req created, did not end:
// a new one, which it returns, has to take it over.
func (s *machineSuite) stillOpen(t *testing.T, dial Dialer, req *machinev1alpha1.CreateMachineRequest, con *consoleSession, what string) *consoleSession {
	t.Helper()
	next := s.console(t, dial, req)
	expectReason(t, con.wait(t), eristatus.ReasonConsoleTakenOver, what)
	return next
}
