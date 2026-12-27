// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package ectoctl

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/spf13/cobra"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/util/retry"

	computev1alpha1 "github.com/ectobase/ectobase/api/compute/v1alpha1"
)

const moveTimeout = 10 * time.Minute

func (a *app) moveCommand() *cobra.Command {
	to, selector, live, timeout := "", "", false, time.Duration(0)
	cmd := &cobra.Command{
		Use:   "move VM --to CELL",
		Short: "Move a VM to another cell, or to another host of its cell",
		Long: `Move asks central for a planned move, shows its progress, and ends when the VM is at its
new place. The VM is shut down and boots there. With --live it moves while it runs,
if its class, its disks, its networks and both hosts allow that.

If CELL is the one that the VM is in, it goes to another host there.

Central knows no order "to this cell". So for the time of the move the VM's
spec.cellSelector allows only that cell, and after it the VM gets its own back. The
labels of the cell are read from its ComputeCell. If you may not read that, say with
--cell-selector which labels only this cell has.

If the move is refused or given up, not over after --timeout, or you interrupt it, it is
taken back: the VM stays where it is. Once the VM has begun to change over, it is too
late for that, and the move goes on.

If ectoctl itself is killed, or loses the API server, nothing is taken back. The move
goes on without it, and the VM keeps the narrow cellSelector, also for a later
recovery: if its cell is lost, no other one takes it. The command that puts it right is
printed before the move begins. Run that before you move the VM again, as ectoctl would
else take the narrow selector for the VM's own.`,
		Example: "  ectoctl move web --to cell-b\n  ectoctl move web --to cell-b --live",
		Args:    exact(1),
	}
	cmd.Flags().StringVar(&to, "to", "", "The cell that the VM goes to (required).")
	cmd.Flags().BoolVar(&live, "live", false, "Move the VM while it runs. It is refused if that is not possible.")
	cmd.Flags().StringVar(&selector, "cell-selector", "", "Labels that only the cell has, as KEY=VALUE[,KEY=VALUE], instead of reading them from the ComputeCell.")
	cmd.Flags().DurationVar(&timeout, "timeout", moveTimeout, "How long the move may take. After that it is taken back.")
	dryRun := dryRunFlag(cmd)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if to == "" {
			return usagef("--to CELL is missing")
		}
		only := (*metav1.LabelSelector)(nil)
		if selector != "" {
			var err error
			if only, err = metav1.ParseToLabelSelector(selector); err != nil {
				return usagef("--cell-selector: %w", err)
			}
		}
		t, err := a.connect()
		if err != nil {
			return err
		}
		mv := &move{target: t, name: args[0], to: to, only: only, mode: computev1alpha1.MigrationModeOffline}
		if live {
			mv.mode = computev1alpha1.MigrationModeLive
		}
		return mv.run(cmd.Context(), timeout, *dryRun)
	}
	return cmd
}

// move is a move of the Machine name to the cell to.
type move struct {
	*target
	name, to string
	// only is the selector for the time of the move.
	only *metav1.LabelSelector
	mode computev1alpha1.MigrationMode
	// before is the Machine as it was when the move was asked for.
	before *computev1alpha1.Machine
}

func (mv *move) run(ctx context.Context, timeout time.Duration, dryRun bool) error {
	m, err := mv.get(ctx)
	if err != nil {
		return err
	}
	if err := movable(m); err != nil {
		return err
	}
	if mv.only == nil {
		if err := mv.find(ctx, m); err != nil {
			return err
		}
	}
	mv.before = m
	if dryRun {
		mv.done("%s", mv.command(mv.order()))
		mv.done("# Wait until it is at its new place: %s", mv.kubectl(true, "get", machine, mv.name, "-w"))
		mv.done("%s", mv.command(mv.back()))
		return nil
	}
	mv.say("moving %s from %s to the cell %s. If ectoctl is killed meanwhile, this puts the VM's own cellSelector back:\n  %s",
		mv.name, m.Status.Host, mv.to, mv.command(mv.back()))
	err = retry.RetryOnConflict(retry.DefaultBackoff, func() error {
		if m, err = mv.get(ctx); err != nil {
			return err
		}
		if err := movable(m); err != nil {
			return err
		}
		mv.before = m
		return mv.apply(ctx, mv.order(), m.ResourceVersion)
	})
	if err != nil {
		// A lost answer may have been a yes.
		if passing(err) || ctx.Err() != nil {
			err = mv.takenBack(ctx, err)
		}
		return err
	}
	start, now := time.Now(), m
	err = mv.wait(ctx, timeout, mv.name+" is not at its new place", func(ctx context.Context) (bool, string, error) {
		m, err := mv.get(ctx)
		if err != nil {
			return false, "", err
		}
		now = m
		done, refused, fresh := mv.arrived(m)
		if refused != "" && (fresh || time.Since(start) > mv.settle) {
			return false, "", fmt.Errorf("%s did not move: %s", mv.name, refused)
		}
		return done, progress(m), nil
	})
	if err != nil {
		return mv.takenBack(ctx, err)
	}
	if err := mv.putBack(ctx); err != nil {
		return fmt.Errorf("%s moved, but keeps the narrow cellSelector: %w\nPut it right with: %s", mv.name, err, mv.command(mv.back()))
	}
	mv.done("%s moved from %s to %s in the cell %s in %.0f s", mv.name, mv.before.Status.Host, now.Status.Host, now.Status.Responsible.Name, time.Since(start).Seconds())
	if cell := now.Status.Responsible.Name; cell != mv.to {
		return fmt.Errorf("that is not the cell %s: --cell-selector allows other cells too", mv.to)
	}
	return nil
}

func (mv *move) get(ctx context.Context) (*computev1alpha1.Machine, error) {
	m, err := mv.client.ComputeV1alpha1().Machines(mv.ns).Get(ctx, mv.name, metav1.GetOptions{})
	return m, mv.missing(err, "Machine", mv.name, atCentral)
}

// movable says why m cannot be asked to move now.
func movable(m *computev1alpha1.Machine) error {
	switch {
	case !m.DeletionTimestamp.IsZero():
		return fmt.Errorf("%s is being deleted", m.Name)
	case computev1alpha1.MigrationActive(m.Status.Migration):
		return fmt.Errorf("%s moves already: %s", m.Name, progress(m))
	case m.Status.Epoch == 0 || m.Status.Host == "":
		return fmt.Errorf("%s runs nowhere, so there is nothing to move. See: ectoctl status %s", m.Name, m.Name)
	case m.Annotations[computev1alpha1.AnnotationMigrate] == strconv.FormatInt(m.Status.Epoch, 10):
		return fmt.Errorf("%s is asked to move already, by the annotation %s", m.Name, computev1alpha1.AnnotationMigrate)
	}
	return nil
}

// find finds the labels that only the cell has.
func (mv *move) find(ctx context.Context, m *computev1alpha1.Machine) error {
	cells := mv.client.ComputeV1alpha1().ComputeCells()
	cell, err := cells.Get(ctx, mv.to, metav1.GetOptions{})
	if apierrors.IsForbidden(err) {
		return fmt.Errorf("you may not read the ComputeCell %s, so say with --cell-selector KEY=VALUE which labels only this cell has. Your operator knows them", mv.to)
	}
	if err != nil {
		return mv.missing(err, "ComputeCell", mv.to, atCentral)
	}
	// One label is easier to read than all of them, and the likely one has the cell's name.
	keys := slices.Sorted(maps.Keys(cell.Labels))
	slices.SortStableFunc(keys, func(a, b string) int { return named(cell, b) - named(cell, a) })
	var sets []map[string]string
	for _, k := range keys {
		sets = append(sets, map[string]string{k: cell.Labels[k]})
	}
	if len(keys) > 1 {
		sets = append(sets, cell.Labels)
	}
	for _, set := range sets {
		found, err := cells.List(ctx, metav1.ListOptions{LabelSelector: labels.SelectorFromSet(set).String(), Limit: 2})
		if err != nil {
			return err
		}
		if len(found.Items) == 1 {
			mv.only = &metav1.LabelSelector{MatchLabels: set}
			break
		}
	}
	if mv.only == nil {
		return fmt.Errorf("no labels tell the cell %s from the others, so a VM cannot be sent there. An operator can give its ComputeCell a label of its own", mv.to)
	}
	if own := m.Spec.CellSelector; own != nil {
		if s, err := metav1.LabelSelectorAsSelector(own); err == nil && !s.Matches(labels.Set(cell.Labels)) {
			mv.say("note: the VM's own cellSelector (%s) does not allow the cell %s. It stays there, but a later recovery or move takes it elsewhere",
				metav1.FormatLabelSelector(own), mv.to)
		}
	}
	return nil
}

func named(cell *computev1alpha1.ComputeCell, key string) int {
	if cell.Labels[key] == cell.Name {
		return 1
	}
	return 0
}

// order asks for the move: it narrows the selector and names the epoch to leave, in one
// patch, so that central never sees the one without the other.
func (mv *move) order() change {
	return change{kind: machine, name: mv.name,
		annotations: map[string]*string{
			computev1alpha1.AnnotationMigrate:     ptr(strconv.FormatInt(mv.before.Status.Epoch, 10)),
			computev1alpha1.AnnotationMigrateMode: ptr(string(mv.mode)),
		},
		spec: map[string]any{"cellSelector": selectorPatch(mv.before.Spec.CellSelector, mv.only)}}
}

// back undoes order.
func (mv *move) back() change {
	mode := (*string)(nil)
	if v, ok := mv.before.Annotations[computev1alpha1.AnnotationMigrateMode]; ok {
		mode = &v
	}
	return change{kind: machine, name: mv.name,
		annotations: map[string]*string{computev1alpha1.AnnotationMigrate: nil, computev1alpha1.AnnotationMigrateMode: mode},
		spec:        map[string]any{"cellSelector": selectorPatch(mv.only, mv.before.Spec.CellSelector)}}
}

// selectorPatch is the merge patch of a cellSelector that makes to of from: a merge patch
// keeps what it does not name.
func selectorPatch(from, to *metav1.LabelSelector) any {
	if to == nil {
		return nil
	}
	p := map[string]any{}
	match := map[string]any{}
	if from != nil {
		for k := range from.MatchLabels {
			match[k] = nil
		}
		if len(from.MatchExpressions) > 0 {
			p["matchExpressions"] = nil
		}
	}
	for k, v := range to.MatchLabels {
		match[k] = v
	}
	if len(match) > 0 {
		p["matchLabels"] = match
	}
	if len(to.MatchExpressions) > 0 {
		p["matchExpressions"] = to.MatchExpressions
	}
	return p
}

// arrived reports whether m is at its new place, or why the move was refused or given up.
// fresh says that the refusal was not there before the move was asked for.
func (mv *move) arrived(m *computev1alpha1.Machine) (done bool, refused string, fresh bool) {
	c := meta.FindStatusCondition(m.Status.Conditions, computev1alpha1.ConditionMigration)
	if c == nil || computev1alpha1.MigrationActive(m.Status.Migration) {
		return false, "", false
	}
	if m.Status.Epoch == mv.before.Status.Epoch {
		switch c.Reason {
		case computev1alpha1.ReasonBlocked:
			// Not by its generation: the new selector alone raises that.
			was := meta.FindStatusCondition(mv.before.Status.Conditions, computev1alpha1.ConditionMigration)
			fresh = was == nil || was.Reason != c.Reason || was.Message != c.Message
		case computev1alpha1.ReasonRolledBack:
			// That of an earlier move stays until central begins this one, which it does only some
			// time after the earlier one ended.
			if equality.Semantic.DeepEqual(ended(m), ended(mv.before)) {
				return false, "", false
			}
			fresh = true
		default:
			return false, "", false
		}
		return false, c.Reason + ": " + c.Message, fresh
	}
	up := m.Status.State == computev1alpha1.MachineStateRunning || m.Spec.Power == computev1alpha1.PowerOff
	who := m.Status.Responsible
	return up && m.Status.Host != "" && who != nil && who.Name != "" && who.Name != central &&
		c.Status == metav1.ConditionTrue && c.Reason == computev1alpha1.ReasonSucceeded, "", false
}

// ended is when the last move of m ended.
func ended(m *computev1alpha1.Machine) *metav1.Time {
	if m.Status.Migration == nil {
		return nil
	}
	return m.Status.Migration.EndTime
}

// progress is what m says of its move, or else what it waits for.
func progress(m *computev1alpha1.Machine) string {
	c := meta.FindStatusCondition(m.Status.Conditions, computev1alpha1.ConditionMigration)
	if c != nil && computev1alpha1.MigrationActive(m.Status.Migration) {
		return explain(machine+" "+m.Name, *c).line()
	}
	if c != nil && c.Reason == computev1alpha1.ReasonRolledBack {
		return "an earlier move was given up, and central waits up to half a minute before the next one"
	}
	return waits(m)
}

// takenBack takes the move back, also after a ^C, and says with why how that ended.
func (mv *move) takenBack(ctx context.Context, why error) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), mv.takeBack)
	defer cancel()
	if ctx.Err() == nil {
		mv.say("taking the move back")
	}
	if err := mv.putBack(ctx); err != nil {
		return fmt.Errorf("%w\nThe move could not be taken back: %w\nIt goes on. Take it back with: %s", why, err, mv.command(mv.back()))
	}
	m, err := mv.get(ctx)
	if err != nil {
		return fmt.Errorf("%w\nThe move is taken back, but how the VM is now is not known: %w", why, err)
	}
	if m.Status.Epoch != mv.before.Status.Epoch {
		return fmt.Errorf("%w\nIt was too late to take the move back: the VM changes over. See: %s", why, mv.hint("status", mv.name))
	}
	// Not over in time is over now: it was taken back.
	if late := (notYet{}); errors.As(why, &late) {
		why = late.error
	}
	return fmt.Errorf("%w\nThe move is taken back, and the VM stays where it is", why)
}

// putBack undoes what of order is still there. What somebody else changed since is theirs.
func (mv *move) putBack(ctx context.Context) error {
	for {
		err := retry.RetryOnConflict(retry.DefaultBackoff, func() error {
			m, err := mv.client.ComputeV1alpha1().Machines(mv.ns).Get(ctx, mv.name, metav1.GetOptions{})
			if apierrors.IsNotFound(err) {
				return nil
			}
			if err != nil {
				return err
			}
			c, order := mv.back(), mv.order()
			for k, v := range order.annotations {
				if now, ok := m.Annotations[k]; !ok || now != *v {
					delete(c.annotations, k)
				}
			}
			if !equality.Semantic.DeepEqual(m.Spec.CellSelector, mv.only) {
				if !equality.Semantic.DeepEqual(m.Spec.CellSelector, mv.before.Spec.CellSelector) {
					mv.say("note: somebody else changed the cellSelector of %s meanwhile, and it stays as it is now", mv.name)
				}
				c.spec = nil
			}
			if len(c.annotations) == 0 && len(c.spec) == 0 {
				return nil
			}
			return mv.apply(ctx, c, m.ResourceVersion)
		})
		if err == nil || !passing(err) || ctx.Err() != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(mv.poll):
		}
	}
}
