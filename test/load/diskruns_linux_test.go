// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package load_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sync/errgroup"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"sigs.k8s.io/controller-runtime/pkg/client"

	computev1alpha1 "github.com/ectobase/ectobase/api/compute/v1alpha1"
	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	storagev1alpha1 "github.com/ectobase/ectobase/api/storage/v1alpha1"
	"github.com/ectobase/ectobase/internal/hosteligibility"
	"github.com/ectobase/ectobase/internal/testenv"
	"github.com/ectobase/ectobase/pkg/sim"
)

// What running Machines get and lose, beside the moves of TestDiskMoves
// (docs/contribute/benchmark.md). -load.disks is the number of disks for each Machine here.

// diskRun is what changes of disks took, by attach and detach, and what each cost.
type diskRun struct {
	N    int
	Took map[string]times
	// Requests are the reads and writes for each change of the kinds that it needs, at central
	// and at the cells. Those that come at rest too are in them.
	Requests map[string]float64
}

// ofDisks are those kinds. Others, as the Leases, come whether or not a disk changes.
var ofDisks = []string{"machines", "volumes", "volumeattachments", "machineinstances", "networkattachments", "hostallocations"}

func (d *diskRun) requests(counts map[string]map[string]float64) {
	d.Requests = map[string]float64{}
	for where, part := range map[string]string{"central": centralAPI, "cells": cellAPI} {
		for name, n := range counts[part] {
			what, kind, _ := strings.Cut(name, " ")
			kind, _, _ = strings.Cut(kind, "/")
			if (what == "read" || what == "write") && slices.Contains(ofDisks, kind) {
				d.Requests[where+" "+what] += n / float64(max(d.N, 1))
			}
		}
	}
}

// machine is what a result was measured on. Times compare only with others of the same one.
type machine struct {
	CPU   string
	Cores int
	// Load is the load average of the last minute, at the end of the phase.
	Load string
}

func thisMachine() machine {
	m := machine{Cores: runtime.NumCPU()}
	b, _ := os.ReadFile("/proc/cpuinfo")
	for l := range strings.Lines(string(b)) {
		if name, v, _ := strings.Cut(l, ":"); strings.TrimSpace(name) == "model name" {
			m.CPU = strings.TrimSpace(v)
			break
		}
	}
	b, _ = os.ReadFile("/proc/loadavg")
	m.Load, _, _ = strings.Cut(string(b), " ")
	return m
}

// running are the Machines as central shows them, each where it runs, by name.
func (w *world) running() []computev1alpha1.Machine {
	w.t.Helper()
	all := &computev1alpha1.MachineList{}
	w.must(w.central.List(w.t.Context(), all, client.InNamespace(w.ns)))
	for _, m := range all.Items {
		if w.cellOf[m.Status.Host] == nil || m.Status.ExecutionEpoch == 0 {
			w.t.Fatalf("central does not show where %s runs", m.Name)
		}
	}
	slices.SortFunc(all.Items, func(a, b computev1alpha1.Machine) int { return strings.Compare(a.Name, b.Name) })
	return all.Items
}

// newDisks makes n disks that no Machine has. Disk i goes between from[i] and to[i], again from the
// start of the lists at their end.
func (d diskView) newDisks(n int, from, to []*computev1alpha1.Machine) []*pair {
	d.t.Helper()
	var all []*pair
	for i := range n {
		p := &pair{from: from[i%len(from)], to: to[i%len(to)], disk: fmt.Sprintf("disk-%04d", i)}
		d.must(d.central.Create(d.t.Context(), d.volume(p.disk)))
		all = append(all, p)
	}
	d.eventually(2*time.Minute, "all the disks are provisioned", func() error {
		for _, p := range all {
			if v, err := d.volumes.Get(p.disk); err != nil {
				return err
			} else if v.Status.Phase != storagev1alpha1.VolumePhaseAvailable {
				return fmt.Errorf("%s is %s", p.disk, v.Status.Phase)
			}
		}
		return nil
	})
	return all
}

// took is how long changes took, by attach and detach and by disk.
type took struct {
	// again: ask until central takes it, as a CSI driver does.
	again bool
	mu    sync.Mutex
	all   map[diskChange]map[string]time.Duration
}

func (t *took) change(ctx context.Context, d diskView, p *pair, action diskChange) error {
	asked := time.Now()
	err := p.change(ctx, d, action)
	for pause := time.Second; err != nil && t.again && !wait.Interrupted(err); pause = min(2*pause, 10*time.Second) {
		select {
		case <-ctx.Done():
		case <-time.After(pause):
		}
		err = p.change(ctx, d, action)
	}
	if err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.all == nil {
		t.all = map[diskChange]map[string]time.Duration{attach: {}, detach: {}}
	}
	t.all[action][p.disk] = time.Since(asked)
	return nil
}

// run is t for n changes.
func (t *took) run(n int) *diskRun {
	d := &diskRun{N: n, Took: map[string]times{}}
	for action, all := range t.all {
		if len(all) > 0 {
			d.Took[string(action)] = timesOf(all)
		}
	}
	return d
}

// changes has all disks attached or detached, at most n at once, and measures it with what
// follows in the three seconds after the last one.
func (d diskView) changes(name string, action diskChange, n int, all []*pair) *result {
	d.t.Helper()
	return d.phase(name, false, false, func(r *result) {
		t := &took{}
		group, ctx := errgroup.WithContext(d.t.Context())
		group.SetLimit(n)
		for _, p := range all {
			group.Go(func() error { return t.change(ctx, d, p, action) })
		}
		d.must(group.Wait())
		r.Disks = t.run(len(all))
		time.Sleep(3 * time.Second)
	})
}

// TestDiskCost has a Machine get disks and lose them, one after the other, while nothing else
// happens: that is what one costs, and how long it takes at best. A quarter of the disks is a
// phase, as one costs more the more its Machine has.
func TestDiskCost(t *testing.T) {
	inEach(t, "disk cost", func(w *world, vms []int) {
		w.grow(vms[0])
		m, d := &w.running()[0], w.watchDisks(t.Context())
		all := d.newDisks(*fixedDisks, []*computev1alpha1.Machine{m}, []*computev1alpha1.Machine{m})
		time.Sleep(settling)
		quarters := slices.Collect(slices.Chunk(all, max(len(all)/4, 1)))
		for i, some := range quarters {
			d.changes(fmt.Sprintf("attach, quarter %d", i+1), attach, 1, some)
		}
		for i, some := range slices.Backward(quarters) {
			d.changes(fmt.Sprintf("detach, quarter %d", i+1), detach, 1, some)
		}
	})
}

// TestDisksAtOnce has a Machine get many disks at the same moment, and lose them so.
func TestDisksAtOnce(t *testing.T) {
	inEach(t, "disks at once", func(w *world, vms []int) {
		w.grow(vms[0])
		m, d := &w.running()[0], w.watchDisks(t.Context())
		all := d.newDisks(*fixedDisks, []*computev1alpha1.Machine{m}, []*computev1alpha1.Machine{m})
		time.Sleep(settling)
		d.changes("attach together", attach, len(all), all)
		d.changes("detach together", detach, len(all), all)
	})
}

// emptied is how many Machines of a host lose their disks in TestDiskBurst, at most.
const emptied = 10

// TestDiskBurst has the Machines of one host lose all their disks at once, and as many others get
// them. Meanwhile ten Machines start, and another host is lost. The same without the disks
// comes first.
func TestDiskBurst(t *testing.T) {
	inEach(t, "disk burst", func(w *world, vms []int) {
		w.grow(vms[len(vms)-1])
		d := w.watchDisks(t.Context())
		on := map[string][]*computev1alpha1.Machine{}
		for _, m := range w.running() {
			on[m.Status.Host] = append(on[m.Status.Host], &m)
		}
		// In the first cell and in the last one the host with the fewest Machines is lost. A host
		// without any would say nothing, and the scheduler fills one host after the other.
		var lost []*sim.Host
		cells := w.env.Cells()
		for _, c := range []*sim.Cell{cells[0], cells[len(cells)-1]} {
			hosts := slices.DeleteFunc(w.loaded(c), func(h *sim.Host) bool { return len(on[h.Name()]) == 0 })
			if len(hosts) == 0 {
				t.Fatalf("no host of %s has a Machine", c.Name())
			}
			h := hosts[len(hosts)-1]
			lost = append(lost, h)
			delete(on, h.Name())
		}
		var from, to []*computev1alpha1.Machine
		for _, h := range w.loaded(cells[0]) {
			if from = on[h.Name()]; len(from) > 0 {
				delete(on, h.Name())
				break
			}
		}
		from = from[:min(len(from), emptied)]
		for _, host := range slices.Sorted(maps.Keys(on)) {
			to = append(to, on[host]...)
		}
		if len(from) == 0 || len(to) < len(from) {
			t.Fatalf("it needs more Machines: %d lose disks, and %d can get them", len(from), len(to))
		}
		all := d.newDisks(len(from)**fixedDisks, from, to[len(to)-len(from):])
		d.changes("fill", attach, 16, all)
		time.Sleep(settling)
		down := map[string]bool{}
		d.burst("quiet", lost[0], down, nil)
		d.burst("disks move", lost[1], down, all)
	})
}

// burst loses h, and once its cell knows, moves all disks while ten Machines start and those of h
// come back elsewhere. Before that, new Machines could still be put on h.
func (d diskView) burst(name string, h *sim.Host, down map[string]bool, all []*pair) {
	d.t.Helper()
	time.Sleep(settling)
	fall := map[types.UID]time.Time{}
	for uid, host := range d.placed(down) {
		if host == h.Name() {
			fall[uid] = time.Time{}
		}
	}
	down[h.Name()] = true
	d.must(h.Kill(d.t.Context()))
	cell, err := client.New(d.cellOf[h.Name()].Config(), client.Options{Scheme: testenv.Scheme()})
	d.must(err)
	d.eventually(5*time.Minute, "the cell knows that "+h.Name()+" is lost", func() error {
		host := &runtimev1alpha1.Host{}
		if err := cell.Get(d.t.Context(), client.ObjectKey{Name: h.Name()}, host); err != nil {
			return err
		}
		if !hosteligibility.Lost(host) {
			return errors.New("not yet")
		}
		return nil
	})
	d.phase(name, false, false, func(r *result) {
		old, added, next := maps.Clone(d.machines), map[types.UID]time.Time{}, time.Now()
		for uid := range fall {
			fall[uid] = next
		}
		o := fell(fall)
		r.Affected = len(o.since)
		t, moved := &took{}, make(chan error, 1)
		go func() {
			group, ctx := errgroup.WithContext(d.t.Context())
			for _, p := range all {
				group.Go(func() error { return t.move(ctx, d, p) })
			}
			moved <- group.Wait()
		}()
		done := false
		d.until(r, 15*time.Minute, "the disks have moved and every Machine runs", func() error {
			if now := time.Now(); len(added) < 10 && !now.Before(next) {
				maps.Copy(added, d.create(len(d.machines)+1))
				next = now.Add(2 * time.Second)
			}
			select {
			case err := <-moved:
				d.must(err)
				done = true
			default:
			}
			o.note(old, d.placed(down), time.Now())
			if n := len(d.view.waited(added)); !done || n < 10 || len(o.since) > 0 {
				return fmt.Errorf("disks moved: %t, %d of 10 new Machines run, %d do not run again", done, n, len(o.since))
			}
			return nil
		})
		r.Runs, r.Stopped, r.Shown = timesOf(o.total), len(o.others), timesOf(d.view.waited(added))
		r.Disks = t.run(len(all))
	})
}

// move takes the disk from one Machine of p, and gives it to the other.
func (t *took) move(ctx context.Context, d diskView, p *pair) error {
	if err := t.change(ctx, d, p, detach); err != nil {
		return err
	}
	p.from, p.to = p.to, p.from
	return t.change(ctx, d, p, attach)
}

// TestDisksAfterCentral has a disk that should move every -load.move-every while central is away for
// a minute. Their users ask again and again, and all of it comes at once when central is back.
func TestDisksAfterCentral(t *testing.T) {
	inEach(t, "disks after central", func(w *world, vms []int) {
		w.grow(vms[len(vms)-1])
		d := w.watchDisks(t.Context())
		var ms []*computev1alpha1.Machine
		for _, m := range w.running() {
			ms = append(ms, &m)
		}
		out := or(time.Minute)
		half := len(ms) / 2
		if half == 0 || out < *moveEvery {
			t.Fatal("it needs two Machines, and a disk to move while central is away")
		}
		all := d.newDisks(int(out / *moveEvery), ms[:half], ms[half:])
		d.changes("fill", attach, 16, all)
		time.Sleep(settling)
		w.must(w.env.Central().Stop(t.Context()))
		w.phase("central was away", true, false, func(r *result) {
			group, ctx := errgroup.WithContext(t.Context())
			took, begin := &took{again: true}, time.Now()
			for i, p := range all {
				group.Go(func() error {
					time.Sleep(time.Until(begin.Add(time.Duration(i) * *moveEvery)))
					return took.move(ctx, d, p)
				})
			}
			time.Sleep(time.Until(begin.Add(out)))
			w.must(w.env.Central().Start(t.Context()))
			back := time.Now()
			w.must(group.Wait())
			r.CaughtUp = time.Since(back).Seconds()
			r.Disks = took.run(len(all))
		})
	})
}
