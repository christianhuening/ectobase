// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package ectoctl

import (
	"context"
	"fmt"
	"slices"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	computev1alpha1 "github.com/ectobase/ectobase/api/compute/v1alpha1"
	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
)

func (a *app) cellCommand() *cobra.Command {
	list := &cobra.Command{
		Use:   "list",
		Short: "List the cells, and whether they take VMs",
		Args:  exact(0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			t, err := a.connect()
			if err != nil {
				return err
			}
			return t.listCells(cmd.Context())
		},
	}
	return group("cell", "List cells, and say which take VMs (at central)",
		"The commands for cells work at central, on the ComputeCells. A cell that is Lost is a\ncase of its own: see ectoctl readmit.",
		list,
		a.lifecycleCommand(computev1alpha1.CellCordoned, "cordon CELL", "Give a cell no new VMs",
			"Cordon sets spec.lifecycle of the ComputeCell to Cordoned: the cell takes no new VMs, and\nkeeps those that it has.",
			"The cell %s takes no new VMs then, also none that another cell gives back. Those that it has stay."),
		a.lifecycleCommand(computev1alpha1.CellDraining, "drain CELL", "Say that a cell is to become empty",
			"Drain sets spec.lifecycle of the ComputeCell to Draining: the cell takes no new VMs, and\nis to become empty. That moves no VM by itself. Move them with ectoctl move, or delete\n"+
				"them. A Machine with evictionStrategy External shows its own controller that it is to\ngo. An active cell is cordoned first, as a cell goes one step at a time.",
			"The cell %s takes no new VMs then. Its VMs are not moved by that: you move or delete each of them."),
		a.lifecycleCommand(computev1alpha1.CellActive, "activate CELL", "Let a cell take VMs again",
			"Activate sets spec.lifecycle of the ComputeCell to Active, after a cordon or a drain.",
			"Central gives new VMs to the cell %s then. It has to be ready for them: ectoctl cell list shows that."),
	)
}

func (t *target) listCells(ctx context.Context) error {
	cells, err := t.client.ComputeV1alpha1().ComputeCells().List(ctx, metav1.ListOptions{})
	if notServed(err) {
		return t.missing(err, "ComputeCell", "", atCentral)
	}
	if err != nil {
		return err
	}
	w := tabwriter.NewWriter(t.Out, 0, 0, 3, ' ', 0)
	_, _ = fmt.Fprintln(w, "NAME\tLIFECYCLE\tCONNECTED\tTAKES VMS\tHOSTS READY\tLOST")
	for i := range cells.Items {
		c := &cells.Items[i]
		hosts, lost := "-", "-"
		if h := c.Status.Health; h != nil {
			hosts = fmt.Sprintf("%d/%d", h.Hosts.Ready, h.Hosts.Total)
		}
		if meta.IsStatusConditionTrue(c.Status.Conditions, computev1alpha1.ConditionLost) {
			lost = "yes: ectoctl readmit " + c.Name
			if !meta.IsStatusConditionTrue(c.Status.Conditions, computev1alpha1.ConditionConnected) {
				lost = "yes"
			}
		}
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", c.Name, lifecycleOf(c), said(c.Status.Conditions, computev1alpha1.ConditionConnected), takes(c), hosts, lost)
	}
	return w.Flush()
}

func lifecycleOf(c *computev1alpha1.ComputeCell) computev1alpha1.CellLifecycle {
	if c.Spec.Lifecycle == "" {
		return computev1alpha1.CellActive
	}
	return c.Spec.Lifecycle
}

// said is the status of a condition in one word.
func said(conditions []metav1.Condition, name string) string {
	c := meta.FindStatusCondition(conditions, name)
	switch {
	case c == nil:
		return "-"
	case c.Status == metav1.ConditionTrue:
		return "yes"
	case c.Status == metav1.ConditionFalse:
		return "no"
	default:
		return "unknown"
	}
}

// placeable are the conditions of a cell that central gives VMs to.
var placeable = []string{computev1alpha1.ConditionRegistered, computev1alpha1.ConditionConnected, computev1alpha1.ConditionHealthReported,
	computev1alpha1.ConditionSchedulingReady, computev1alpha1.ConditionTrusted}

// takes says whether central gives the cell new VMs, or the first reason why not.
func takes(c *computev1alpha1.ComputeCell) string {
	if c.Spec.Revoked {
		return "no: revoked"
	}
	if !c.DeletionTimestamp.IsZero() {
		return "no: is being deleted"
	}
	if l := lifecycleOf(c); l != computev1alpha1.CellActive {
		return "no: " + string(l)
	}
	for _, name := range placeable {
		switch condition := meta.FindStatusCondition(c.Status.Conditions, name); {
		case condition == nil:
			return "no: " + name + " is not known"
		case condition.Status != metav1.ConditionTrue:
			return "no: " + name + "=" + string(condition.Status) + "/" + condition.Reason
		}
	}
	if meta.IsStatusConditionTrue(c.Status.Conditions, computev1alpha1.ConditionLost) {
		return "no: Lost"
	}
	return "yes"
}

// steps are the lifecycles in their order. The API takes one step at a time.
var steps = []computev1alpha1.CellLifecycle{computev1alpha1.CellActive, computev1alpha1.CellCordoned, computev1alpha1.CellDraining}

func (a *app) lifecycleCommand(to computev1alpha1.CellLifecycle, use, short, long, claims string) *cobra.Command {
	cmd := &cobra.Command{Use: use, Short: short, Long: long, Args: exact(1)}
	yes := cmd.Flags().Bool("yes", false, "Do not ask.")
	dryRun := dryRunFlag(cmd)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		ctx, name := cmd.Context(), args[0]
		t, err := a.connect()
		if err != nil {
			return err
		}
		c, err := t.client.ComputeV1alpha1().ComputeCells().Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return t.missing(err, "ComputeCell", name, atCentral)
		}
		now := lifecycleOf(c)
		from, target := slices.Index(steps, now), slices.Index(steps, to)
		if from < 0 {
			return fmt.Errorf("the cell %s is %s, and ectoctl does not take that back", name, now)
		}
		if from == target {
			a.done("%s is %s already", name, to)
			return nil
		}
		var changes []change
		for from != target {
			if from < target {
				from++
			} else {
				from--
			}
			changes = append(changes, change{kind: computeCell, name: name, spec: map[string]any{"lifecycle": string(steps[from])}})
		}
		if *dryRun {
			for _, c := range changes {
				a.done("%s", t.command(c))
			}
			return nil
		}
		if err := a.confirm(claim{text: fmt.Sprintf(claims, name), flag: "yes", set: *yes}); err != nil {
			return err
		}
		for _, c := range changes {
			if err := t.apply(ctx, c, ""); err != nil {
				return err
			}
		}
		a.done("%s is %s", name, to)
		return nil
	}
	return cmd
}

func (a *app) hostCommand() *cobra.Command {
	list := &cobra.Command{
		Use:   "list",
		Short: "List the hosts of a cell",
		Args:  exact(0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			t, err := a.connect()
			if err != nil {
				return err
			}
			return t.listHosts(cmd.Context())
		},
	}
	return group("host", "List the hosts of a cell, and empty one (at the cell)",
		"The commands for hosts work in the API of a cell, as its administrator: choose its context\nwith --context.",
		list, a.drainCommand(), a.undrainCommand())
}

func (t *target) listHosts(ctx context.Context) error {
	hosts, err := t.client.RuntimeV1alpha1().Hosts().List(ctx, metav1.ListOptions{})
	if notServed(err) {
		return t.missing(err, "Host", "", atTheCell)
	}
	if err != nil {
		return err
	}
	w := tabwriter.NewWriter(t.Out, 0, 0, 3, ' ', 0)
	_, _ = fmt.Fprintln(w, "NAME\tREADY\tLOST\tDRAIN\tCPU\tMEMORY")
	for _, h := range hosts.Items {
		drain := "-"
		if h.Spec.Drain {
			drain = "under way"
			if meta.IsStatusConditionTrue(h.Status.Conditions, runtimev1alpha1.ConditionDrained) {
				drain = "empty"
			}
		}
		lost := said(h.Status.Conditions, runtimev1alpha1.ConditionLost)
		if lost == "-" {
			lost = "no"
		}
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", h.Name, said(h.Status.Conditions, runtimev1alpha1.ConditionReady), lost, drain,
			h.Spec.Resources.Cpu(), h.Spec.Resources.Memory())
	}
	return w.Flush()
}

func drained(name string, drain bool) change {
	return change{kind: host, name: name, spec: map[string]any{"drain": drain}}
}

func (a *app) drainCommand() *cobra.Command {
	w := waitFlags{}
	cmd := &cobra.Command{
		Use:   "drain HOST",
		Short: "Move all VMs off a host, and wait until it is empty",
		Long: `Drain sets spec.drain of the Host. The host takes nothing new, and its VMs go to other
hosts of the cell, or to another cell if this one has no room. They move live where that is
possible, and are shut down and booted elsewhere otherwise.

If you interrupt it, the drain goes on. ectoctl host undrain ends it.`,
		Args: exact(1),
	}
	yes := cmd.Flags().Bool("yes", false, "Do not ask.")
	dryRun := dryRunFlag(cmd)
	w.add(cmd, time.Hour, false)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		ctx, name := cmd.Context(), args[0]
		t, err := a.connect()
		if err != nil {
			return err
		}
		h, err := t.client.RuntimeV1alpha1().Hosts().Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return t.missing(err, "Host", name, atTheCell)
		}
		if *dryRun {
			a.done("%s", t.command(drained(name, true)))
			if w.wait {
				a.done("%s", t.kubectl(false, "wait", host+"/"+name, "--for=condition=Drained", "--timeout="+w.timeout.String()))
			}
			return nil
		}
		if !h.Spec.Drain {
			text := "All VMs leave the host " + name + ". One that cannot move live is shut down, and boots elsewhere."
			if meta.IsStatusConditionTrue(h.Status.Conditions, runtimev1alpha1.ConditionLost) {
				text = "The host " + name + " is lost, so no VM moves off it: the cell recovers them. The drain keeps new VMs away if it comes back."
			}
			if err := a.confirm(claim{text: text, flag: "yes", set: *yes}); err != nil {
				return err
			}
			if err := t.apply(ctx, drained(name, true), ""); err != nil {
				return err
			}
		}
		if !w.wait {
			a.done("%s: the drain is asked for", name)
			return nil
		}
		err = a.wait(ctx, w.timeout, name+" is not empty", func(ctx context.Context) (bool, string, error) {
			h, err := t.client.RuntimeV1alpha1().Hosts().Get(ctx, name, metav1.GetOptions{})
			if err != nil {
				return false, "", t.missing(err, "Host", name, atTheCell)
			}
			if !h.Spec.Drain {
				return false, "", fmt.Errorf("somebody else ended the drain of %s", name)
			}
			c := meta.FindStatusCondition(h.Status.Conditions, runtimev1alpha1.ConditionDrained)
			if c == nil {
				return false, "", nil
			}
			return c.Status == metav1.ConditionTrue && c.ObservedGeneration >= h.Generation, c.Message, nil
		})
		if err != nil {
			return fmt.Errorf("%w\nThe drain goes on. To end it: %s", err, t.hint("host", "undrain", name))
		}
		a.done("%s is empty", name)
		a.say("To remove it, switch it off first: while its computelet runs, it registers again as a host that takes VMs.\nThen: %s", t.kubectl(false, "delete", host, name))
		return nil
	}
	return cmd
}

func (a *app) undrainCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "undrain HOST",
		Short: "Let a host take VMs again",
		Long: `Undrain takes spec.drain of the Host back. A VM that has not left yet stays. Those that
have left do not come back by themselves.`,
		Args: exact(1),
	}
	yes := cmd.Flags().Bool("yes", false, "Do not ask.")
	dryRun := dryRunFlag(cmd)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		ctx, name := cmd.Context(), args[0]
		t, err := a.connect()
		if err != nil {
			return err
		}
		h, err := t.client.RuntimeV1alpha1().Hosts().Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return t.missing(err, "Host", name, atTheCell)
		}
		if *dryRun {
			a.done("%s", t.command(drained(name, false)))
			return nil
		}
		if !h.Spec.Drain {
			a.done("%s is not drained", name)
			return nil
		}
		if err := a.confirm(claim{text: "The host " + name + " takes VMs again. It has to be fit for that.", flag: "yes", set: *yes}); err != nil {
			return err
		}
		if err := t.apply(ctx, drained(name, false), ""); err != nil {
			return err
		}
		a.done("%s takes VMs again", name)
		return nil
	}
	return cmd
}
