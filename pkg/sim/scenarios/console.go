//go:build unix

// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package scenarios

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"k8s.io/client-go/rest"

	computev1alpha1 "github.com/ectobase/ectobase/api/compute/v1alpha1"
	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	"github.com/ectobase/ectobase/internal/console"
)

var consoleSession = withLoss("console",
	"Somebody has the console of a VM open. Another one opens it, and the first session ends. The VM moves live to another cell, comes back offline, and loses its host: each time the session ends and says why, and a new one reaches the VM where it runs now. While central is away, the cell gives its administrator the console. It ends when the Machine is deleted.",
	func(ctx context.Context, w *world) error {
		here, there := w.cells[0], w.cells[1]
		if err := w.volume(ctx, "vm"); err != nil {
			return err
		}
		m := w.machine("vm", w.cells[:1], withVolume("vm"))
		if err := w.create(ctx, m); err != nil {
			return err
		}
		if err := w.liveNetwork(ctx); err != nil {
			return err
		}
		first, err := w.openConsole(ctx, m)
		if err != nil {
			return err
		}
		s, err := w.openConsole(ctx, m)
		if err != nil {
			return err
		}
		_ = first.conn.Write([]byte("too late"))
		if err := first.ends(ctx, w, "another session was opened", runtimev1alpha1.ConsoleTakenOver); err != nil {
			return err
		}
		if err := s.echoes(ctx, w, "second"); err != nil {
			return err
		}
		if out := s.output(); strings.Contains(out, "too late") {
			return w.unexpected("nothing of a session arrives once the next one is open", fmt.Errorf("the guest got %q", out), 0)
		}

		for _, move := range []struct {
			to   *cell
			mode computev1alpha1.MigrationMode
		}{{there, computev1alpha1.MigrationModeLive}, {here, computev1alpha1.MigrationModeOffline}} {
			if err := w.moveTo(ctx, m, move.to, move.mode); err != nil {
				return err
			}
			if err := s.ends(ctx, w, fmt.Sprintf("the VM moved to %s (%s)", move.to.Name(), move.mode), runtimev1alpha1.ConsoleMoved); err != nil {
				return err
			}
			if s, err = w.openConsole(ctx, m); err != nil {
				return err
			}
		}

		c, h, err := w.cellOf(ctx, m)
		if err != nil {
			return err
		}
		w.atTheEnd(func(ctx context.Context) error { return w.returnHost(ctx, c, h) })
		n := w.count(m)
		if err := h.Kill(ctx); err != nil {
			return err
		}
		if err := s.ends(ctx, w, "the host is lost", runtimev1alpha1.ConsoleUnreachable, runtimev1alpha1.ConsoleMoved); err != nil {
			return err
		}
		if err := w.runsAt(ctx, m, n+1); err != nil {
			return err
		}
		if s, err = w.openConsole(ctx, m); err != nil {
			return err
		}

		w.atTheEnd(w.env.Central().Start)
		if err := w.env.Central().Stop(ctx); err != nil {
			return err
		}
		if err := s.ends(ctx, w, "central is away", runtimev1alpha1.ConsoleUnreachable); err != nil {
			return err
		}
		run := w.run(m, n+1)
		if s, err = w.openConsoleAt(ctx, c.Config(), "runtime.ectobase.dev/v1alpha1", "machineinstances", run); err != nil {
			return fmt.Errorf("central is away:\n%w", err)
		}
		if err := w.env.Central().Start(ctx); err != nil {
			return err
		}
		if err := s.echoes(ctx, w, "still there"); err != nil {
			return fmt.Errorf("central is back:\n%w", err)
		}
		if s, err = w.openConsole(ctx, m); err != nil {
			return err
		}
		if err := w.central.Delete(ctx, m); err != nil {
			return err
		}
		return s.ends(ctx, w, "the Machine is deleted", runtimev1alpha1.ConsoleDeleted)
	}, TwoCells, TwoHosts, LiveNetwork)

// consoleClient is one session, whose output it collects.
type consoleClient struct {
	what string
	conn *console.Conn

	mu  sync.Mutex
	out strings.Builder
	end error
}

// openConsole opens the console of m through central, and has the guest answer.
func (w *world) openConsole(ctx context.Context, m *computev1alpha1.Machine) (*consoleClient, error) {
	return w.openConsoleAt(ctx, w.env.Central().Config(), "compute.ectobase.dev/v1alpha1", "machines", m.Name)
}

func (w *world) openConsoleAt(ctx context.Context, api *rest.Config, group, resource, name string) (*consoleClient, error) {
	s := &consoleClient{what: "the console of " + resource + "/" + name}
	path := strings.TrimSuffix(api.Host, "/") + "/apis/" + group + "/namespaces/" + w.ns + "/" + resource + "/" + name + "/console"
	if err := w.await(ctx, s.what+" opens", func() (err error) {
		s.conn, err = console.Dial(ctx, api, path)
		return err
	}); err != nil {
		return nil, err
	}
	w.atTheEnd(func(context.Context) error { s.conn.Close(nil); return nil })
	go func() {
		for {
			b, err := s.conn.Read()
			s.mu.Lock()
			s.out.Write(b)
			s.end = err
			s.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	return s, s.echoes(ctx, w, fmt.Sprintf("hello %d", time.Now().UnixNano()))
}

func (s *consoleClient) output() string { s.mu.Lock(); defer s.mu.Unlock(); return s.out.String() }

func (s *consoleClient) ended() error { s.mu.Lock(); defer s.mu.Unlock(); return s.end }

// echoes types text, which the simulated guest sends back.
func (s *consoleClient) echoes(ctx context.Context, w *world, text string) error {
	if err := s.conn.Write([]byte(text)); err != nil {
		return fmt.Errorf("%s: %w", s.what, errors.Join(err, s.ended()))
	}
	return w.await(ctx, s.what+" shows what was typed", func() error {
		if out := s.output(); !strings.Contains(out, text) {
			return fmt.Errorf("%q, and its end is %v", out, s.ended())
		}
		return nil
	})
}

// ends waits until s has ended, with one of reasons.
func (s *consoleClient) ends(ctx context.Context, w *world, why string, reasons ...runtimev1alpha1.ConsoleReason) error {
	return w.await(ctx, fmt.Sprintf("%s: %s ends with %v", why, s.what, reasons), func() error {
		var end *console.End
		err := s.ended()
		if err == nil {
			return errors.New("it is open")
		}
		if !errors.As(err, &end) {
			return fmt.Errorf("it ended without a reason: %w", err)
		}
		for _, r := range reasons {
			if end.Reason == r {
				return nil
			}
		}
		return err
	})
}
