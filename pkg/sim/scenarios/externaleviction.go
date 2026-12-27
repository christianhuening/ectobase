//go:build unix

// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package scenarios

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	computev1alpha1 "github.com/ectobase/ectobase/api/compute/v1alpha1"
	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	"github.com/ectobase/ectobase/pkg/sim"
)

var externalEviction = scenario("external-eviction",
	"A host is drained with two Machines that their own controllers evict (evictionStrategy External), and one that moves as usual. The two run on, no place is held for them, and they do not hold up the third. The drain is taken back once, and nobody asks for them any more. The next time, the controller of one makes a replacement and deletes it. The other one's never answers: the host names it, until an operator has it moved.",
	func(ctx context.Context, w *world) error {
		c := w.cells[0]
		from := c.Hosts()[0]
		external := func(m *computev1alpha1.Machine) { m.Spec.EvictionStrategy = computev1alpha1.EvictionStrategyExternal }
		all := []*computev1alpha1.Machine{
			w.machine("answered", []*cell{c}, external), w.machine("unanswered", []*cell{c}, external), w.machine("plain", []*cell{c}),
		}
		if err := w.together(ctx, c, from, all...); err != nil {
			return err
		}
		answered, unanswered, plain := all[0], all[1], all[2]
		two := all[:2]
		stops, err := w.watchStops(ctx, c.api)
		if err != nil {
			return err
		}
		oneByOne, err := w.watchPlaces(ctx, c)
		if err != nil {
			return err
		}

		w.atTheEnd(func(ctx context.Context) error { return w.setDrain(ctx, c, from, false) })
		if err := w.setDrain(ctx, c, from, true); err != nil {
			return err
		}
		for _, m := range two {
			if err := w.evictionAsked(ctx, m, computev1alpha1.ReasonHostDrain); err != nil {
				return fmt.Errorf("the host %s is drained:\n%w", from.Name(), err)
			}
		}
		if err := w.runsAt(ctx, plain, 2); err != nil {
			return fmt.Errorf("the host %s is drained, and the VMs that stay there hold up no other:\n%w", from.Name(), err)
		}
		if err := w.waitsForControllers(ctx, c, from, two...); err != nil {
			return err
		}
		if err := w.undrain(ctx, c, from); err != nil {
			return err
		}
		for _, m := range two {
			if err := w.evictionAsked(ctx, m, ""); err != nil {
				return fmt.Errorf("the drain of the host %s is taken back:\n%w", from.Name(), err)
			}
		}

		if err := w.setDrain(ctx, c, from, true); err != nil {
			return err
		}
		if err := w.replaces(ctx, c, answered); err != nil {
			return err
		}
		if err := w.waitsForControllers(ctx, c, from, unanswered); err != nil {
			return err
		}
		if err := errors.Join(stops.of(w.run(unanswered, 1)), oneByOne(1)); err != nil {
			return fmt.Errorf("a drain does not touch a Machine that its own controller evicts:\n%w", err)
		}

		// The operator's order. It gives the Machine a new range, as each move by central.
		if err := w.annotate(ctx, w.central, unanswered, computev1alpha1.AnnotationReschedule, "nobody answers"); err != nil {
			return err
		}
		w.newRange(unanswered, 2, true)
		if err := w.moved(ctx, unanswered, w.rangeOf(unanswered).epoch, computev1alpha1.MigrationModeOffline, "External"); err != nil {
			return fmt.Errorf("an operator has %s moved:\n%w", unanswered.Name, err)
		}
		if err := w.runsAt(ctx, unanswered, 2); err != nil {
			return err
		}
		if err := w.evictionAsked(ctx, unanswered, ""); err != nil {
			return fmt.Errorf("%s runs elsewhere:\n%w", unanswered.Name, err)
		}
		return w.leftEmpty(ctx, c, from)
	}, TwoHosts)

// evictionAsked waits until the Machine m says for reason that its controller is to evict it,
// or no such thing if that is empty.
func (w *world) evictionAsked(ctx context.Context, m *computev1alpha1.Machine, reason string) error {
	expected := "the Machine " + m.Name + " asks nobody to evict it (no EvictionRequested)"
	if reason != "" {
		expected = "the Machine " + m.Name + " asks its controller to evict it (EvictionRequested is " + reason + ")"
	}
	return w.await(ctx, expected, func() error {
		if err := w.central.Get(ctx, client.ObjectKeyFromObject(m), m); err != nil {
			return err
		}
		c := meta.FindStatusCondition(m.Status.Conditions, computev1alpha1.ConditionEvictionRequested)
		if reason == "" && c != nil || reason != "" && (c == nil || c.Status != metav1.ConditionTrue || c.Reason != reason) {
			return errors.New(condition(m.Status.Conditions, computev1alpha1.ConditionEvictionRequested))
		}
		return nil
	}, w.inCentral("get machine "+m.Name+" -o yaml"), w.inCells("get machineinstances -o yaml"))
}

// waitsForControllers waits until nothing but machines is on the drained host h, and h names them.
func (w *world) waitsForControllers(ctx context.Context, c *cell, h *sim.Host, machines ...*computev1alpha1.Machine) error {
	return w.drainSays(ctx, c, h, fmt.Sprintf("waits for the controllers of its %d Machines, and names them", len(machines)), func(d *metav1.Condition) bool {
		if d == nil || d.Status != metav1.ConditionFalse || d.Reason != runtimev1alpha1.ReasonDraining || !strings.HasPrefix(d.Message, fmt.Sprintf("%d instance(s)", len(machines))) {
			return false
		}
		for _, m := range machines {
			if !strings.Contains(d.Message, m.Namespace+"/"+m.Name) {
				return false
			}
		}
		return true
	})
}

// replaces plays the controller of the Machine m: once it is asked to evict m, it makes
// another one with a volume of its own, and deletes m when that runs.
func (w *world) replaces(ctx context.Context, c *cell, m *computev1alpha1.Machine) error {
	if err := w.evictionAsked(ctx, m, computev1alpha1.ReasonHostDrain); err != nil {
		return err
	}
	host := m.Status.Host
	next := w.machine(m.Name+"-2", []*cell{c}, func(n *computev1alpha1.Machine) { n.Spec.EvictionStrategy = m.Spec.EvictionStrategy })
	if err := w.create(ctx, next); err != nil {
		return fmt.Errorf("the controller of %s makes a replacement:\n%w", m.Name, err)
	}
	if next.Status.Host == host {
		return w.unexpected("the replacement of "+m.Name+" is not on the drained host "+host, errors.New(machineLine(next)), 0, w.inCentral("get machineinstances -o yaml"))
	}
	return w.remove(ctx, m)
}
