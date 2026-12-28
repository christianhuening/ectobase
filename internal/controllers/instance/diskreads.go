// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package instance

import (
	"context"
	"fmt"

	"k8s.io/client-go/util/workqueue"
	"sigs.k8s.io/controller-runtime/pkg/client"

	computev1alpha1 "github.com/ectobase/ectobase/api/compute/v1alpha1"
	storagev1alpha1 "github.com/ectobase/ectobase/api/storage/v1alpha1"
)

// machineVolumes reads the Volumes past the cache, in spec order. A missing
// Volume leaves a nil entry. The reads do not depend on one another.
func (r *Reconciler) machineVolumes(ctx context.Context, m *computev1alpha1.Machine) ([]*storagev1alpha1.Volume, error) {
	return readDisks(ctx, len(m.Spec.Volumes), func(i int) (*storagev1alpha1.Volume, error) {
		name := m.Spec.Volumes[i].VolumeRef.Name
		v := &storagev1alpha1.Volume{}
		found, err := lookupIn(ctx, r.APIReader, v, client.ObjectKey{Namespace: m.Namespace, Name: name})
		if err != nil {
			return nil, fmt.Errorf("reading volume %s: %w", name, err)
		}
		if !found {
			return nil, nil
		}
		return v, nil
	})
}

// readDisks overlaps independent reads of a single Machine. Bound the load
// on central, join every reader and keep the order of the results and errors.
// A cancelled batch has no result: a read skipped is not a missing disk.
func readDisks[T any](ctx context.Context, n int, get func(int) (T, error)) ([]T, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	values, errs := make([]T, n), make([]error, n)
	read := func(i int) {
		values[i], errs[i] = get(i)
	}
	if n == 1 {
		read(0)
	} else {
		workqueue.ParallelizeUntil(ctx, 4, n, read)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}
	return values, nil
}
