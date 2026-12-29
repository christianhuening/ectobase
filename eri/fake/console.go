// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package fake

import (
	"errors"
	"io"
	"maps"
	"slices"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/ectobase/ectobase/eri/eristatus"
	corev1alpha1 "github.com/ectobase/ectobase/eri/gen/ectobase/eri/core/v1alpha1"
	machinev1alpha1 "github.com/ectobase/ectobase/eri/gen/ectobase/eri/machine/v1alpha1"
)

// consoleBuffer is how much output waits for a caller that does not read. The
// oldest is dropped.
const consoleBuffer = 64 << 10

// consoleSession is the console session of a machine. The fake's lock guards it.
type consoleSession struct {
	// ended has why the session ends, once.
	ended chan error
	// out is the output that the caller did not get yet, more says that there
	// is some.
	out  []byte
	more chan struct{}
}

// end ends the session with err. Only the first one counts.
func (s *consoleSession) end(err error) {
	select {
	case s.ended <- err:
	default:
	}
}

// endConsole ends e's console session, if it has one, with err. The guest gets
// no input of it from here on. The caller holds f.mu.
func (e *machineEntry) endConsole(err error) {
	if e.console != nil {
		e.console.end(err)
		e.console = nil
	}
}

// endStaleConsoles ends the console sessions of the holders of machineID whose
// epoch is over. The caller holds f.mu.
func (f *MachineRuntime) endStaleConsoles(machineID string) {
	for _, e := range f.machines {
		if e.console == nil || e.ref.GetMachineId() != machineID {
			continue
		}
		if err := f.tracker.Use(machineID, e.ref.GetId(), e.ref.GetEpoch()); err != nil {
			e.endConsole(err)
		}
	}
}

// handedOver reports whether a migration of e handed it over, or may have.
func (e *machineEntry) handedOver() bool {
	return slices.ContainsFunc(slices.Collect(maps.Values(e.attempts)), func(a *migrationAttempt) bool {
		return a.status.GetTransferStarted() || (a.link != nil && a.link.CompleteForwarded(a.status.GetAttemptId()))
	})
}

func (e *machineEntry) errHandedOver() error {
	return eristatus.StaleEpoch("machine %s migrated away, or may have", e.ref.GetId())
}

// Console is a session on the serial console of a guest that echoes each byte
// while it runs. It keeps no output from before a session.
func (f *MachineRuntime) Console(stream grpc.BidiStreamingServer[machinev1alpha1.ConsoleRequest, machinev1alpha1.ConsoleResponse]) error {
	first, err := stream.Recv()
	if err != nil {
		return err
	}
	if first.GetStart() == nil {
		return status.Error(codes.InvalidArgument, "the first Console message must be start")
	}
	e, s, err := f.openConsole(first.GetStart().GetRef())
	if err != nil {
		return err
	}
	defer func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		if e.console == s {
			e.console = nil
		}
	}()
	if err := stream.SendHeader(nil); err != nil {
		return err
	}
	go func() {
		for {
			msg, err := stream.Recv()
			switch {
			case errors.Is(err, io.EOF):
				s.end(nil)
				return
			case err != nil:
				s.end(err)
				return
			case msg.GetStart() != nil:
				s.end(status.Error(codes.InvalidArgument, "start may only be the first Console message"))
				return
			}
			f.typed(e, s, msg.GetStdin())
		}
	}()
	// On its own, as it waits for a caller that does not read. The end of the
	// call ends it.
	go func() {
		for {
			select {
			case <-stream.Context().Done():
				return
			case <-s.more:
			}
			f.mu.Lock()
			out := s.out
			s.out = nil
			f.mu.Unlock()
			if len(out) == 0 {
				continue // the round before took it
			}
			if err := stream.Send(&machinev1alpha1.ConsoleResponse{Stdout: out}); err != nil {
				return
			}
		}
	}()
	return <-s.ended
}

// openConsole opens a session of the machine that ref names, and ends the one
// before.
func (f *MachineRuntime) openConsole(ref *machinev1alpha1.MachineRef) (*machineEntry, *consoleSession, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, err := f.use(ref)
	if err != nil {
		return nil, nil, err
	}
	e.refresh(time.Now())
	switch {
	case e.mode == corev1alpha1.GrantMode_GRANT_MODE_MIGRATION_TARGET:
		return nil, nil, status.Errorf(codes.FailedPrecondition, "machine %s is a migration target that was not promoted", ref.GetId())
	case e.handedOver():
		return nil, nil, e.errHandedOver()
	}
	e.endConsole(eristatus.ConsoleTakenOver("machine %s has a newer console session", ref.GetId()))
	e.console = &consoleSession{ended: make(chan error, 1), more: make(chan struct{}, 1)}
	return e, e.console, nil
}

// typed gives the guest of e what the caller of s typed. A guest that does not
// run gets nothing.
func (f *MachineRuntime) typed(e *machineEntry, s *consoleSession, data []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !e.guestRuns(time.Now()) || e.terminated || e.console != s {
		return
	}
	e.typed = append(e.typed, data...)
	s.out = append(s.out, data...)
	s.out = s.out[max(0, len(s.out)-consoleBuffer):]
	select {
	case s.more <- struct{}{}:
	default:
	}
}
