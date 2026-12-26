// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package fake

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	corev1alpha1 "github.com/ectobase/ectobase/eri/gen/ectobase/eri/core/v1alpha1"
)

// fenceID is one Fence of a volume: whose it was, and up to which epoch. Every block
// is one Fence's, and goes with that alone.
type fenceID struct {
	// cell and assignment are those of a cell's call, empty for central's.
	cell, assignment string
	upTo             int64
}

func fenceOf(ref *corev1alpha1.DelegationRef, upTo int64) fenceID {
	return fenceID{cell: ref.GetCellUid(), assignment: ref.GetAssignmentUid(), upTo: upTo}
}

// addressFence is one host address a Fence cut off.
type addressFence struct {
	addr string
	by   fenceID
}

// fencedAddresses are the host addresses the Fence calls of a VolumeRuntime
// carried (FenceRequest host_addresses), by volume: all of them, and those no
// Unfence lifted.
type fencedAddresses struct {
	seen     map[string]map[string]struct{}
	standing map[string]map[addressFence]struct{}
	// made is how many standing ones there ever were.
	made int
}

// record adds addrs, the host addresses of the Fence by of subject. They stand if
// stand is true.
func (a *fencedAddresses) record(subject string, by fenceID, addrs []string, stand bool) {
	for _, addr := range addrs {
		add(&a.seen, subject, addr)
		if stand && add(&a.standing, subject, addressFence{addr, by}) {
			a.made++
		}
	}
}

// add reports whether k is new in the set of subject.
func add[K comparable](sets *map[string]map[K]struct{}, subject string, k K) (added bool) {
	if *sets == nil {
		*sets = map[string]map[K]struct{}{}
	}
	if (*sets)[subject] == nil {
		(*sets)[subject] = map[K]struct{}{}
	}
	_, there := (*sets)[subject][k]
	(*sets)[subject][k] = struct{}{}
	return !there
}

// lift ends the address fences of subject that are of a Fence ends names.
func (a *fencedAddresses) lift(subject string, ends func(fenceID) bool) {
	maps.DeleteFunc(a.standing[subject], func(f addressFence, _ struct{}) bool { return ends(f.by) })
}

// blocked are the addresses that some Fence of any subject cuts off.
func (a *fencedAddresses) blocked() []string {
	addrs := map[string]struct{}{}
	for _, fences := range a.standing {
		for f := range fences {
			addrs[f.addr] = struct{}{}
		}
	}
	return slices.Sorted(maps.Keys(addrs))
}

// cutOff makes every one of hosts not Ready that has an address some Fence of
// any subject cut off.
func (a *fencedAddresses) cutOff(targets []*corev1alpha1.HostTarget, hosts []*corev1alpha1.HostReadiness) {
	blocked := a.blocked()
	for i, t := range targets {
		if slices.ContainsFunc(t.GetAddresses(), func(addr string) bool { return slices.Contains(blocked, addr) }) {
			hosts[i].Ready, hosts[i].ReadyReason, hosts[i].Message = false, "OutstandingHostFence", "an address fence cuts the host off"
		}
	}
}

// of returns every host address a Fence of subject carried, sorted.
func (a *fencedAddresses) of(subject string) []string {
	return slices.Sorted(maps.Keys(a.seen[subject]))
}

// stand returns the addresses of subject that a Fence ends names still cuts off, sorted.
func (a *fencedAddresses) stand(subject string, ends func(fenceID) bool) []string {
	addrs := map[string]struct{}{}
	for f := range a.standing[subject] {
		if ends(f.by) {
			addrs[f.addr] = struct{}{}
		}
	}
	return slices.Sorted(maps.Keys(addrs))
}

func anyFence(fenceID) bool { return true }

// BlockByAddress makes the fake a backend that cuts off a lost host by its addresses
// alone. A client of a host whose every address a Fence named is not excluded itself: it
// writes again as soon as the last Fence that names one of them is lifted (Unfence),
// if it still runs. The clients of any other fenced attachment are excluded one by one.
// AssessHosts reports a host not Ready (OutstandingHostFence) while one of its addresses
// is cut off.
//
// Call it before the fake serves. Without it the addresses are only on record, until
// Unfence, and cut nobody off: the fake excludes every fenced client by itself.
func (f *VolumeRuntime) BlockByAddress() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.byAddress = true
}

// left says what still stands of the Fences of volume id that ends names: their
// addresses, and the clients they excluded.
func (f *VolumeRuntime) left(volumeID string, ends func(fenceID) bool) (addresses, clients []string) {
	excluded := f.clientsOf(func(c *client) bool {
		by, fenced := f.fencers[c.attachment]
		return c.volume == volumeID && c.excluded && fenced && ends(by)
	})
	return f.fenced.stand(volumeID, ends), slices.Sorted(maps.Keys(excluded))
}

// standing is the message of an Unfence that lifts nothing.
func standing(addresses, clients []string) string {
	var left []string
	if len(addresses) > 0 {
		left = append(left, "the addresses "+strings.Join(addresses, ", ")+" are cut off")
	}
	if len(clients) > 0 {
		left = append(left, fmt.Sprintf("%d client(s) are excluded", len(clients)))
	}
	return strings.Join(left, ", and ")
}

// EndExclusions is the clean-up of a backend that found out by itself that none of the
// fenced clients of volume id is left: it ends their exclusions.
func (f *VolumeRuntime) EndExclusions(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	maps.DeleteFunc(f.clients, func(_ string, c *client) bool { return c.volume == id && c.excluded })
}
