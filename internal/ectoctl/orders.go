// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package ectoctl

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	computev1alpha1 "github.com/ectobase/ectobase/api/compute/v1alpha1"
	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
)

const orderTimeout = 10 * time.Minute

func (a *app) recoverCommand() *cobra.Command {
	w := waitFlags{}
	cmd := &cobra.Command{
		Use:   "recover VM",
		Short: "Cut the present run of a VM off, and start it anew",
		Long: `Recover cuts the present run of a VM off from its disks and networks, whatever its host
does, and starts the VM again from its disks. A VM that is being deleted goes instead.
Use it when a wait does not end, or when you cannot wait for it: ectoctl status says when
a wait ends by itself.

The guest is not shut down first. What it has not written to its disks is lost, and
writes that it was told are done may be missing. There is never a second writer: the
next run starts only after the storage and the network cut the old one off.

It does nothing while the VM's cell is lost. If the host is lost, a storage may still ask
whether the host is off: this order does not answer that, ectoctl confirm-off does.

It takes the right "recover" on machines at central. If you interrupt it, the order stays.`,
		Args: exact(1),
	}
	c := claim{flag: "last-writes-may-be-lost"}
	cmd.Flags().BoolVar(&c.set, c.flag, false, "You accept that the last writes of the guest may be lost, or it does not run any more. Without it you are asked.")
	dryRun := dryRunFlag(cmd)
	w.add(cmd, orderTimeout, false)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		ctx, name := cmd.Context(), args[0]
		t, err := a.connect()
		if err != nil {
			return err
		}
		m, err := t.client.ComputeV1alpha1().Machines(t.ns).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return t.missing(err, "Machine", name, atCentral)
		}
		if m.Status.Epoch == 0 {
			return fmt.Errorf("%s has not run yet, so there is nothing to recover. See: %s", name, t.hint("status", name))
		}
		if r := meta.FindStatusCondition(m.Status.Conditions, computev1alpha1.ConditionRecovery); r != nil && r.Reason == computev1alpha1.ReasonAwaitingExclusion {
			return fmt.Errorf("the cell of %s is lost, and this order does nothing until that is settled: %s", name, r.Message)
		}
		order := change{kind: machine, name: name, annotations: map[string]*string{computev1alpha1.AnnotationRecover: ptr(strconv.FormatInt(m.Status.Epoch, 10))}}
		if *dryRun {
			a.done("%s", t.command(order))
			return nil
		}
		where := "It has no host now"
		if m.Status.Host != "" {
			where = "It is on the host " + m.Status.Host
		}
		c.text = fmt.Sprintf("%s is %s. %s.\nIts present run (epoch %d) is cut off, and it starts again from its disks.\n"+
			"The guest is not shut down first. What it has not written to its disks is lost, and writes that\nit was told are done may be missing. You accept that, or the VM does not run any more.", name, state(m), where, m.Status.Epoch)
		if w := waits(m); w != "" {
			c.text = "At the moment: " + w + "\n\n" + c.text
		}
		if err := a.confirm(c); err != nil {
			return err
		}
		if err := t.apply(ctx, order, ""); err != nil {
			return err
		}
		if !w.wait {
			a.done("%s: the recovery of epoch %d is ordered", name, m.Status.Epoch)
			return nil
		}
		from, result := m.Status.Epoch, ""
		err = a.wait(ctx, w.timeout, name+" is not recovered", func(ctx context.Context) (bool, string, error) {
			m, err := t.client.ComputeV1alpha1().Machines(t.ns).Get(ctx, name, metav1.GetOptions{})
			if apierrors.IsNotFound(err) {
				result = name + " is gone"
				return true, "", nil
			}
			if err != nil {
				return false, "", err
			}
			if m.Status.Epoch > from {
				if how, done := reached(m, power(m)); done {
					result = how
					return true, "", nil
				}
			}
			return false, waits(m), nil
		})
		if err != nil {
			return fmt.Errorf("%w\nThe order stays. See: %s", err, t.hint("status", name))
		}
		a.done("%s", result)
		return nil
	}
	return cmd
}

func power(m *computev1alpha1.Machine) computev1alpha1.Power {
	if m.Spec.Power == "" {
		return computev1alpha1.PowerOn
	}
	return m.Spec.Power
}

func (a *app) confirmOffCommand() *cobra.Command {
	w, evidence := waitFlags{}, ""
	cmd := &cobra.Command{
		Use:   "confirm-off FENCE --evidence TEXT",
		Short: "Say that the lost host of a Fence is off",
		Long: `Confirm-off is your word that the host which a Fence is about is switched off, or was
restarted since it was lost, so that no VM that ran there runs any more. A storage that
cannot tell that by itself waits for it. The VM is then started elsewhere.

Nothing checks your word. If a VM still runs there, two VMs write to the same volume,
which destroys the data, or use the same MAC and IP address. A host that is only
disconnected may come back with its VMs: switch it off first.

The Machine's message names the Fence. If it says "in cell C", the Fence is in the API of
that cell: choose its context with --context. Your word counts for this Fence alone, so
do the same for each Fence of the host that asks.

At central it takes the right "confirm-exclusion" on fences, and in a cell its administrator.`,
		Example: `  ectoctl -n shop confirm-off web-4711.e3 --evidence "powered off, ticket 4711"`,
		Args:    exact(1),
	}
	c := claim{flag: "host-is-off"}
	cmd.Flags().StringVar(&evidence, "evidence", "", "How you know it, for those who look later (required).")
	cmd.Flags().BoolVar(&c.set, c.flag, false, "The host is switched off, or was restarted since it was lost. Without it you are asked.")
	dryRun := dryRunFlag(cmd)
	w.add(cmd, orderTimeout, false)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if evidence = strings.TrimSpace(evidence); evidence == "" {
			return usagef("--evidence TEXT is missing: how do you know that the host is off?")
		}
		ctx, name := cmd.Context(), args[0]
		t, err := a.connect()
		if err != nil {
			return err
		}
		f, err := t.client.RuntimeV1alpha1().Fences(t.ns).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return t.missing(err, "Fence", name, atTheCell+", or in central")
		}
		if runtimev1alpha1.HostLetGo(f) {
			a.done("%s needs no confirmation: its host is there, and has let go", name)
			return nil
		}
		order := change{kind: fence, name: name, annotations: map[string]*string{runtimev1alpha1.AnnotationHostExclusionConfirmed: &evidence}}
		if *dryRun {
			a.done("%s", t.command(order))
			return nil
		}
		was := meta.IsStatusConditionTrue(f.Status.Conditions, runtimev1alpha1.ConditionComplete)
		hosts := hostsOf(f)
		c.text = fmt.Sprintf("The Fence %s cuts off the Machine %s, up to epoch %d. Its host: %s.\n\n"+
			"This host is switched off, or it was restarted since it was lost, so that no VM that ran there\nruns any more.\n\n"+
			"Nothing checks this. If a VM still runs there, two VMs write to the same volume, which destroys\n"+
			"the data, or use the same MAC and IP address. A host that is only disconnected may come back\nwith its VMs: switch it off first.",
			name, f.Spec.MachineRef.Name, runtimev1alpha1.FencedUpTo(f), hosts)
		if !f.Spec.HostExclusionRequired {
			c.text += "\n\nThis Fence does not ask for it now."
		}
		if err := a.confirm(c); err != nil {
			return err
		}
		if err := t.apply(ctx, order, ""); err != nil {
			return err
		}
		if !w.wait {
			a.done("%s: it is confirmed that the host is off", name)
			return nil
		}
		err = a.wait(ctx, w.timeout, "the Fence "+name+" is not Complete", func(ctx context.Context) (bool, string, error) {
			f, err := t.client.RuntimeV1alpha1().Fences(t.ns).Get(ctx, name, metav1.GetOptions{})
			if apierrors.IsNotFound(err) {
				return true, "", nil
			}
			if err != nil {
				return false, "", err
			}
			if meta.IsStatusConditionTrue(f.Status.Conditions, runtimev1alpha1.ConditionComplete) {
				return true, "", nil
			}
			return false, pending(f), nil
		})
		if err != nil {
			return fmt.Errorf("%w\nThe confirmation stays", err)
		}
		if was {
			a.done("%s: it is confirmed that the host is off", name)
			if !meta.IsStatusConditionTrue(f.Status.Conditions, runtimev1alpha1.ConditionLifted) {
				a.say("The old run was cut off already. If the Fence still blocks something, end it with: %s", t.kubectl(true, "delete", fence, name, "--wait=false"))
			}
			return nil
		}
		a.done("%s is complete: the old run is cut off, and the VM can start elsewhere", name)
		return nil
	}
	return cmd
}

// hostsOf names the host that f is about, as far as f says it.
func hostsOf(f *runtimev1alpha1.Fence) string {
	if h := f.Labels[runtimev1alpha1.LabelHost]; h != "" {
		return h
	}
	var names []string
	for _, cell := range runtimev1alpha1.FenceCells(f) {
		if h, _ := runtimev1alpha1.FenceHost(f, cell.Name); h != "" {
			names = append(names, h+" in the cell "+cell.Name)
		} else {
			names = append(names, "not known, in the cell "+cell.Name)
		}
	}
	if len(names) == 0 {
		return "not known. Read the message of the Machine first"
	}
	return strings.Join(names, ", and ")
}

// pending says which enforcers of f have not cut the epoch off yet.
func pending(f *runtimev1alpha1.Fence) string {
	var waits []string
	for _, name := range f.Spec.Enforcers {
		if runtimev1alpha1.Enforced(f, name) {
			continue
		}
		if e := runtimev1alpha1.EnforcerStatus(f, name); e != nil && e.Message != "" {
			name += " (" + e.Message + ")"
		}
		waits = append(waits, name)
	}
	if len(waits) == 0 {
		return ""
	}
	return "it waits for " + strings.Join(waits, ", ")
}

func (a *app) readmitCommand() *cobra.Command {
	w := waitFlags{}
	cmd := &cobra.Command{
		Use:   "readmit CELL",
		Short: "Take a lost cell back",
		Long: `Readmit takes a cell back that central had declared lost, once central hears from it
again. Its VMs are not touched, and it gets new ones.

It is refused while the cell is not connected. If you confirmed for this loss that
nothing runs in the cell any more, its VMs were started elsewhere. Then the cell has to
have ended the old ones first: look in the cell with

  kubectl get machineinstances -A

whether one of the recovered epochs is still there.

It waits for a recovery of a VM of this cell that is under way. To give a cell up
instead, see "A lost cell" in the documentation: that is an annotation on the
ComputeCell, and ectoctl has no command for it.

It takes the right "confirm-exclusion" on computecells at central.`,
		Args: exact(1),
	}
	yes := cmd.Flags().Bool("yes", false, "Do not ask, if the exclusion of the cell was not confirmed for this loss.")
	gone := claim{flag: "old-runs-are-gone"}
	cmd.Flags().BoolVar(&gone.set, gone.flag, false, "None of the runs that were recovered elsewhere is left in the cell. Without it you are asked, if the cell's exclusion was confirmed.")
	dryRun := dryRunFlag(cmd)
	w.add(cmd, orderTimeout, false)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		ctx, name := cmd.Context(), args[0]
		t, err := a.connect()
		if err != nil {
			return err
		}
		cells := t.client.ComputeV1alpha1().ComputeCells()
		cell, err := cells.Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return t.missing(err, "ComputeCell", name, atCentral)
		}
		lost := meta.FindStatusCondition(cell.Status.Conditions, computev1alpha1.ConditionLost)
		if lost == nil || lost.Status != metav1.ConditionTrue {
			a.done("%s is not lost", name)
			return nil
		}
		loss := computev1alpha1.LossID(cell)
		if loss == "" {
			return fmt.Errorf("the message of Lost names no loss: %s", lost.Message)
		}
		if connected := meta.FindStatusCondition(cell.Status.Conditions, computev1alpha1.ConditionConnected); connected == nil || connected.Status != metav1.ConditionTrue {
			why := "central has not looked yet"
			if connected != nil {
				why = connected.Reason + ": " + connected.Message
			}
			return fmt.Errorf("central does not hear from %s, so it cannot be taken back: %s", name, why)
		}
		order := change{kind: computeCell, name: name, annotations: map[string]*string{computev1alpha1.AnnotationReadmit: &loss}}
		if *dryRun {
			a.done("%s", t.command(order))
			return nil
		}
		c := claim{flag: "yes", set: *yes, text: fmt.Sprintf("Central hears from %s again (loss %s). The cell kept its VMs, and nobody confirmed that nothing\nruns there, so none of them was started elsewhere.\n"+
			"The cell is healthy again, and central may give it VMs.", name, loss)}
		if computev1alpha1.ExclusionConfirmed(cell) {
			gone.text = fmt.Sprintf("It was confirmed for this loss (%s) that nothing runs in %s any more, and its VMs were started elsewhere.\n"+
				"The cell has ended what it still ran of them: none of the recovered epochs is left there.\nThis shows them, in the cell: kubectl get machineinstances -A", loss, name)
			c = gone
		}
		if err := a.confirm(c); err != nil {
			return err
		}
		if err := t.apply(ctx, order, ""); err != nil {
			return err
		}
		if !w.wait {
			a.done("%s: its readmission is ordered", name)
			return nil
		}
		err = a.wait(ctx, w.timeout, name+" is not readmitted", func(ctx context.Context) (bool, string, error) {
			cell, err := cells.Get(ctx, name, metav1.GetOptions{})
			if err != nil {
				return false, "", t.missing(err, "ComputeCell", name, atCentral)
			}
			switch now := computev1alpha1.LossID(cell); {
			case !meta.IsStatusConditionTrue(cell.Status.Conditions, computev1alpha1.ConditionLost):
				return true, "", nil
			case now != loss:
				return false, "", errors.New(name + " was lost once more meanwhile. Look at it again")
			}
			return false, meta.FindStatusCondition(cell.Status.Conditions, computev1alpha1.ConditionLost).Message, nil
		})
		if err != nil {
			return fmt.Errorf("%w\nThe order stays", err)
		}
		a.done("%s is taken back", name)
		return nil
	}
	return cmd
}
