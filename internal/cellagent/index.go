// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package cellagent

import (
	"sigs.k8s.io/controller-runtime/pkg/client"

	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	"github.com/ectobase/ectobase/internal/index"
)

// byProviderLease finds the reports of a provider by the name of the Lease that it holds in
// the cell while it runs there (providerLease).
var byProviderLease = index.Index{Name: "cell-agent/provider-lease", Of: func(obj client.Object) []string {
	if report, ok := obj.(*runtimev1alpha1.HostProviderStatus); ok {
		if name := providerLease(report.Spec.ProviderRef); name != "" {
			return []string{name}
		}
	}
	return nil
}}

// indexes are all that this package's controllers list by in either cache.
var indexes = []index.Index{index.InstanceName, index.Host, index.MachineUID, byProviderLease}

// addInstanceNames adds what delivery and pruning list by to central's cache and to the
// cell's. The cell agent attaches central late, when both run already.
func addInstanceNames(caches ...client.FieldIndexer) error {
	for _, c := range caches {
		if err := index.InstanceName.Add(c, &runtimev1alpha1.NetworkAttachment{}, &runtimev1alpha1.VolumeAttachment{}); err != nil {
			return err
		}
	}
	return nil
}
