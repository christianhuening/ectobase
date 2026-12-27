// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package ectoctl

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/spf13/cobra"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	computev1alpha1 "github.com/ectobase/ectobase/api/compute/v1alpha1"
)

const powerTimeout = 10 * time.Minute

func (a *app) startCommand() *cobra.Command {
	return a.powerCommand(computev1alpha1.PowerOn, &cobra.Command{
		Use:   "start VM",
		Short: "Switch a VM on, and wait until it runs",
		Long: `Start sets spec.power of the Machine to On, and waits until the VM runs. It does not
wait for the guest to boot. If it takes longer than --timeout, or you interrupt it, the
VM still starts as soon as it can.`,
	})
}

func (a *app) stopCommand() *cobra.Command {
	return a.powerCommand(computev1alpha1.PowerOff, &cobra.Command{
		Use:   "stop VM",
		Short: "Shut a VM down, and wait until it is off",
		Long: `Stop sets spec.power of the Machine to Off, and waits until the VM is off. The guest is
asked to shut down. If it does not in time, its host ends it. The VM keeps its disks and
addresses. If you interrupt it, the VM is still shut down.`,
	})
}

func (a *app) powerCommand(power computev1alpha1.Power, cmd *cobra.Command) *cobra.Command {
	w := waitFlags{}
	dryRun := dryRunFlag(cmd)
	w.add(cmd, powerTimeout, false)
	cmd.Args = exact(1)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		t, err := a.connect()
		if err != nil {
			return err
		}
		if *dryRun {
			a.done("%s", t.command(powered(args[0], power)))
			return nil
		}
		return t.power(cmd.Context(), args[0], power, w)
	}
	return cmd
}

func (a *app) restartCommand() *cobra.Command {
	w := waitFlags{}
	cmd := &cobra.Command{
		Use:   "restart VM",
		Short: "Stop a VM, and start it again",
		Long: `Restart is stop and then start. The guest is shut down, and boots again on the same host
if nothing else happens.

If you interrupt it, or it ends after --timeout, before the VM is off, then the VM stays
off until you start it. The message says so.`,
		Args: exact(1),
	}
	dryRun := dryRunFlag(cmd)
	w.add(cmd, powerTimeout, true)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		t, err := a.connect()
		if err != nil {
			return err
		}
		name := args[0]
		if *dryRun {
			a.done("%s", t.command(powered(name, computev1alpha1.PowerOff)))
			a.done("%s", t.kubectl(true, "wait", machine+"/"+name, "--for=jsonpath={.status.state}=Stopped", "--timeout="+w.timeout.String()))
			a.done("%s", t.command(powered(name, computev1alpha1.PowerOn)))
			return nil
		}
		if err := t.power(cmd.Context(), name, computev1alpha1.PowerOff, w); err != nil {
			if errors.As(err, &notYet{}) || errors.Is(err, errInterrupted) {
				err = fmt.Errorf("%w\n%s is told to stop, and stays off until: %s", err, name, t.hint("start", name))
			}
			return err
		}
		if err := t.power(cmd.Context(), name, computev1alpha1.PowerOn, w); err != nil {
			return fmt.Errorf("%w\n%s was stopped. If it does not start: %s", err, name, t.hint("start", name))
		}
		return nil
	}
	return cmd
}

func powered(name string, power computev1alpha1.Power) change {
	return change{kind: machine, name: name, spec: map[string]any{"power": string(power)}}
}

// power switches the Machine name, and waits for that.
func (t *target) power(ctx context.Context, name string, power computev1alpha1.Power, w waitFlags) error {
	if err := t.apply(ctx, powered(name, power), ""); err != nil {
		return err
	}
	if !w.wait {
		t.done("%s: power %s is asked for", name, power)
		return nil
	}
	result := ""
	what := name + " does not run"
	if power == computev1alpha1.PowerOff {
		what = name + " is not off"
	}
	err := t.wait(ctx, w.timeout, what, func(ctx context.Context) (bool, string, error) {
		m, err := t.client.ComputeV1alpha1().Machines(t.ns).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return false, "", t.missing(err, "Machine", name, atCentral)
		}
		if now := m.Spec.Power; now != power && (now != "" || power != computev1alpha1.PowerOn) {
			return false, "", fmt.Errorf("somebody else set the power of %s to %s meanwhile", name, now)
		}
		done := false
		result, done = reached(m, power)
		say := waits(m)
		if say == "" {
			say = "it is " + state(m)
		}
		return done, say, nil
	})
	if err != nil {
		return err
	}
	t.done("%s", result)
	return nil
}

func state(m *computev1alpha1.Machine) string {
	if m.Status.State == "" {
		return string(computev1alpha1.MachineStatePending)
	}
	return string(m.Status.State)
}

// reached reports whether m is as power wants it, and says how it is.
func reached(m *computev1alpha1.Machine, power computev1alpha1.Power) (string, bool) {
	if !seen(m) {
		return "", false
	}
	if power == computev1alpha1.PowerOn {
		if m.Status.State != computev1alpha1.MachineStateRunning || meta.FindStatusCondition(m.Status.Conditions, computev1alpha1.ConditionInstanceReady) != nil {
			return "", false
		}
		where := "host " + m.Status.Host
		if who := m.Status.Responsible; who != nil && who.Name != "" && who.Name != central {
			where += " in the cell " + who.Name
		}
		return fmt.Sprintf("%s runs on %s", m.Name, where), true
	}
	switch m.Status.State {
	case computev1alpha1.MachineStateStopped:
		return m.Name + " is off", true
	case computev1alpha1.MachineStateTerminated:
		// Neither the guest nor the storage answered. It starts at a new epoch.
		return m.Name + " is off: its host had to end it", true
	}
	// Without a place there is nothing to stop, unless an earlier run is not over yet.
	if meta.IsStatusConditionFalse(m.Status.Conditions, computev1alpha1.ConditionHostScheduled) && m.Status.Host == "" &&
		!meta.IsStatusConditionFalse(m.Status.Conditions, computev1alpha1.ConditionRecovery) {
		return m.Name + " is off: it has no place yet", true
	}
	return "", false
}

// seen reports whether central has looked at m as it is now: it stamps these conditions with
// the generation, and one of them is always there.
func seen(m *computev1alpha1.Machine) bool {
	for _, name := range []string{computev1alpha1.ConditionVolumesReady, computev1alpha1.ConditionDelegationReady} {
		if c := meta.FindStatusCondition(m.Status.Conditions, name); c != nil {
			return c.ObservedGeneration >= m.Generation
		}
	}
	return false
}
