// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package compute

import (
	"context"
	"slices"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/apimachinery/pkg/util/validation/field"

	"github.com/ectobase/ectobase/api/internal/netplugin"
	"github.com/ectobase/ectobase/api/internal/resources"
	"github.com/ectobase/ectobase/eri/capability"
)

// Validate implements apiserver-kit's Validater (create).
func (o *MachineClass) Validate(_ context.Context) field.ErrorList {
	return validateMachineClass(o)
}

// ValidateUpdate implements apiserver-kit's ValidateUpdater (update).
func (o *MachineClass) ValidateUpdate(_ context.Context, _ runtime.Object) field.ErrorList {
	return validateMachineClass(o)
}

func validateMachineClass(c *MachineClass) field.ErrorList {
	errs := resources.Validate(c.Spec.Resources, field.NewPath("spec", "resources"))
	if mig := c.Spec.Migration; mig != nil {
		modes, seen := []MigrationMode{MigrationModeLive, MigrationModeOffline}, sets.New[MigrationMode]()
		p := field.NewPath("spec", "migration", "modes")
		for i, mode := range mig.Modes {
			path := p.Index(i)
			if !slices.Contains(modes, mode) {
				errs = append(errs, field.NotSupported(path, mode, modes))
			}
			if seen.Has(mode) {
				errs = append(errs, field.Duplicate(path, mode))
			}
			seen.Insert(mode)
		}
		if !seen.Has(MigrationModeOffline) {
			errs = append(errs, field.Invalid(p, mig.Modes, "must include Offline"))
		}
	}
	return errs
}

// validateCellClasses checks a cell's capacity report: one entry per class
// name, no negative count.
func validateCellClasses(classes []CellClassStatus, p *field.Path) field.ErrorList {
	var errs field.ErrorList
	seen := sets.New[string]()
	for i, c := range classes {
		path := p.Index(i)
		switch {
		case c.Name == "":
			errs = append(errs, field.Required(path.Child("name"), ""))
		case seen.Has(c.Name):
			errs = append(errs, field.Duplicate(path.Child("name"), c.Name))
		}
		seen.Insert(c.Name)
		if c.Allocatable < 0 {
			errs = append(errs, field.Invalid(path.Child("allocatable"), c.Allocatable, "must not be negative"))
		}
		if c.Allocated < 0 {
			errs = append(errs, field.Invalid(path.Child("allocated"), c.Allocated, "must not be negative"))
		}
	}
	return errs
}

// validateNetworkProfiles checks a cell's profiles: each lists a plugin
// once, by a valid name, with known device kinds without duplicates and
// valid typed attributes (as a Host's networkPlugins; see
// netplugin.ValidateAttributes).
func validateNetworkProfiles(profiles []CellNetworkProfile, p *field.Path) field.ErrorList {
	var errs field.ErrorList
	for i, prof := range profiles {
		seen := map[string]bool{}
		for j, np := range prof.Plugins {
			pp := p.Index(i).Child("plugins").Index(j)
			if err := capability.ValidName(np.Name); err != nil {
				errs = append(errs, field.Invalid(pp.Child("name"), np.Name, err.Error()))
			} else if seen[np.Name] {
				errs = append(errs, field.Duplicate(pp.Child("name"), np.Name))
			}
			seen[np.Name] = true
			errs = append(errs, netplugin.ValidateDeviceKinds(np.DeviceKinds, pp.Child("deviceKinds"))...)
			errs = append(errs, netplugin.ValidateAttributes(np.Attributes, pp.Child("attributes"))...)
		}
	}
	return errs
}
