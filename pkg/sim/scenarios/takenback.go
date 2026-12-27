//go:build unix

// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package scenarios

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"sigs.k8s.io/controller-runtime/pkg/client"

	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	storagev1alpha1 "github.com/ectobase/ectobase/api/storage/v1alpha1"
	"github.com/ectobase/ectobase/eri/eristatus"
	"github.com/ectobase/ectobase/pkg/sim"
)

// takenBack has the backends told what central never tells them while its own record is
// right. So the calls are the simulator's, and central's record stays as it is.
//
// The last step is the control: the same release without the condition takes the network
// from the VM that runs.
var takenBack = scenario("taken-back",
	"A VM went live to another cell. A central that does not know that takes back what it had prepared there: every provider refuses, and the VM keeps its disk and its network. Without that condition the VM would lose its network.",
	func(ctx context.Context, w *world) error {
		m, err := w.mayGoLive(ctx)
		if err != nil {
			return err
		}
		stops, err := w.watchStops(ctx, w.cells[0].api, w.cells[1].api)
		if err != nil {
			return err
		}
		to := w.cells[1]
		if err := w.goesLive(ctx, m, w.cells[0], to, stops, nil, nil); err != nil {
			return err
		}
		x, err := w.execution(ctx, to, m)
		if err != nil {
			return err
		}
		disk, nic := &runtimev1alpha1.VolumeAttachment{}, &runtimev1alpha1.NetworkAttachment{}
		diskUsed, nicUsed := &runtimev1alpha1.VolumeAttachment{}, &runtimev1alpha1.NetworkAttachment{}
		for _, get := range []struct {
			api  client.Client
			name string
			o    client.Object
		}{
			{w.central, copyName(m.Name, m.Status.Epoch) + "." + volumeName, disk}, {to.api, x.Name + "." + volumeName, diskUsed},
			{w.central, copyName(m.Name, m.Status.Epoch) + "." + interfaceName, nic}, {to.api, x.Name + "." + interfaceName, nicUsed},
		} {
			if err := get.api.Get(ctx, w.key(get.name), get.o); err != nil {
				return err
			}
		}
		storage, network := w.env.Provider(disk.Labels[storagev1alpha1.LabelVolumePool]), w.env.Provider(nic.Labels[runtimev1alpha1.LabelProvider])
		// keeps: the backends still have what the VM uses.
		keeps := func(attachment string) (bool, error) {
			all, err := w.env.Holdings(ctx)
			return slices.ContainsFunc(all, func(h sim.Holdings) bool {
				return strings.HasPrefix(h.Part, "the backend of ") && slices.Contains(h.Attachments, attachment)
			}), err
		}
		refuses := func(what, reason string, err error) error {
			if err == nil || !strings.Contains(err.Error(), reason) {
				return w.unexpected(what+" is refused with "+reason, fmt.Errorf("the answer: %w", err), 0)
			}
			return nil
		}
		for what, of := range map[string]struct {
			provider   *sim.Provider
			grant      client.Object
			attachment string
		}{"the disk": {storage, disk, diskUsed.BackendAttachmentID()}, "the interface": {network, nic, nicUsed.BackendAttachmentID()}} {
			err := of.provider.TakesBack(ctx, of.grant)
			if errors.Is(err, sim.ErrExternal) {
				leaveOut(ctx, "not checked: that %s is not taken back, as its provider is not simulated", what)
				continue
			}
			if err := refuses("the release of "+what+" as one that nobody took over", eristatus.ReasonDelegationTakenOver, err); err != nil {
				return err
			}
			if has, err := keeps(of.attachment); err != nil || !has {
				return w.unexpected("the VM keeps "+what, errors.Join(err, errors.New("its backend has no "+of.attachment)), 0)
			}
		}
		if now, err := w.execution(ctx, to, m); err != nil || now.UID != x.UID || !running(now) {
			return w.unexpected("the VM of "+m.Name+" runs on in "+to.Name(), errors.Join(err, errors.New(line(now))), 0, w.lookBetween(w.cells[0], to)...)
		}

		if err := storage.Releases(ctx, disk); !errors.Is(err, sim.ErrExternal) {
			if err := refuses("the release of a disk that a host uses", eristatus.ReasonReleaseRequired, err); err != nil {
				return err
			}
		}
		switch err := network.Releases(ctx, nic); {
		case errors.Is(err, sim.ErrExternal):
			return nil
		case err != nil:
			return err
		}
		if has, err := keeps(nicUsed.BackendAttachmentID()); err != nil || has {
			return w.unexpected("the control: a release without the condition takes the network from the VM", errors.Join(err, errors.New("the backend still has "+nicUsed.BackendAttachmentID())), 0)
		}
		return w.remove(ctx, m)
	}, TwoCells)
