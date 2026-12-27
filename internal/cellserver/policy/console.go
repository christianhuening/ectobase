// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package policy

import (
	"fmt"
	"slices"

	"k8s.io/apiserver/pkg/authentication/user"
	"k8s.io/apiserver/pkg/authorization/authorizer"

	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	"github.com/ectobase/ectobase/internal/console/subresource"
)

const (
	// GroupCentralConsole is the identity with which central's API server opens the
	// consoles of a cell's VMs, its CN and its one group. As a provider's it is of the
	// providers' CA, never of the cell's own.
	GroupCentralConsole = "ectobase:central-console"
	// ServerName is the CN of the cell-apiserver's certificate, which has no group. With it
	// the cell-apiserver opens consoles at its hosts, which take them from nobody else. It is
	// no identity at the cell's own API.
	ServerName = "ectobase-cell-apiserver"
)

// validateConsole is ValidateIdentity for the two identities of the console.
func validateConsole(name string, groups []string) error {
	switch {
	case name == ServerName:
		return fmt.Errorf("the certificate of %s is that of the API server itself, and no client of it", ServerName)
	case (name == GroupCentralConsole || slices.Contains(groups, GroupCentralConsole)) && (name != GroupCentralConsole || len(groups) != 1):
		return fmt.Errorf("the certificate of central's console has the CN %s and exactly one group, the same", GroupCentralConsole)
	}
	return nil
}

// centralConsole is the authorizer of GroupCentralConsole: it opens consoles, and nothing else.
func centralConsole(u user.Info, a authorizer.Attributes) (authorizer.Decision, string, error) {
	wellFormed := u.GetName() == GroupCentralConsole &&
		!slices.ContainsFunc(u.GetGroups(), func(g string) bool { return g != GroupCentralConsole && g != user.AllAuthenticated })
	if wellFormed && subresource.IsRequest(a) && a.GetVerb() == "create" &&
		a.GetAPIGroup() == runtimev1alpha1.SchemeGroupVersion.Group && a.GetResource() == "machineinstances" {
		return authorizer.DecisionAllow, "", nil
	}
	return authorizer.DecisionDeny, "central's console may only open consoles", nil
}
