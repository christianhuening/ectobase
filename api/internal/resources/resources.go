// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

// Package resources checks what a MachineClass asks for and a Host offers.
package resources

import (
	"slices"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/validation/field"
)

// Validate requires exactly the resources the host scheduler fits.
func Validate(list corev1.ResourceList, p *field.Path) field.ErrorList {
	var errs field.ErrorList
	supported := []corev1.ResourceName{corev1.ResourceCPU, corev1.ResourceMemory}
	for _, name := range supported {
		q, ok := list[name]
		switch {
		case !ok:
			errs = append(errs, field.Required(p.Key(string(name)), ""))
		case q.Sign() <= 0:
			errs = append(errs, field.Invalid(p.Key(string(name)), q.String(), "must be greater than zero"))
		}
	}
	for name := range list {
		if !slices.Contains(supported, name) {
			errs = append(errs, field.NotSupported(p.Key(string(name)), string(name), supported))
		}
	}
	return errs
}
