// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

func TestHostConsoleAddress(t *testing.T) {
	for address, ok := range map[string]bool{
		"": true, "10.0.0.1:9444": true, "[fd00::1]:9444": true, "127.0.0.1:9444": true,
		"10.0.0.1": false, "host-1:9444": false, "10.0.0.1:0": false, "0.0.0.0:9444": false, "[::]:9444": false, "https://10.0.0.1:9444": false,
	} {
		h := &Host{Spec: HostSpec{Resources: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1"), corev1.ResourceMemory: resource.MustParse("1Gi")}},
			Status: HostStatus{ConsoleAddress: address}}
		if errs := h.Validate(t.Context()); (len(errs) == 0) != ok {
			t.Errorf("%q: %v", address, errs)
		}
	}
}
