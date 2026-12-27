// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package policy

import (
	"testing"

	"k8s.io/apiserver/pkg/authentication/user"
	"k8s.io/apiserver/pkg/authorization/authorizer"

	"github.com/ectobase/ectobase/internal/console"
)

// TestConsoleRights: who opens the console of a run. A web socket begins with a GET, so that
// is judged as the verb create: nobody who only reads opens one.
func TestConsoleRights(t *testing.T) {
	as := func(name string, groups ...string) user.Info {
		return &user.DefaultInfo{Name: name, Groups: append(groups, user.AllAuthenticated)}
	}
	for who, tt := range map[string]struct {
		u    user.Info
		want bool
	}{
		"a cell admin":                  {as("alice", GroupCellAdmins), true},
		"central's console":             {as(GroupCentralConsole, GroupCentralConsole), true},
		"a cell viewer, who reads all":  {as("prometheus", GroupCellViewers), false},
		"nobody in particular":          {as("bob"), false},
		"a host":                        {as("system:hypervisor:a", GroupHypervisors), false},
		"a volume provider":             {as("system:provider:volumepool/ssd", GroupCellProviders), false},
		"a network provider":            {as("system:provider:evpn", GroupCellProviders), false},
		"the cell agent":                {as(GroupCellAgent, GroupCellAgent), false},
		"the cell scheduler":            {as(GroupCellScheduler, GroupCellScheduler), false},
		"the cell controller manager":   {as(GroupCellControllerManager, GroupCellControllerManager), false},
		"central's group, another name": {as("alice", GroupCentralConsole), false},
		"central's group and admins":    {as(GroupCentralConsole, GroupCentralConsole, GroupCellAdmins), false},
	} {
		for _, verb := range []string{"get", "create"} {
			d, _, err := authorize(Options{HostLeaseNamespace: "ectobase-system"}, authorizer.AttributesRecord{User: tt.u, Verb: verb, APIGroup: "runtime.ectobase.dev", APIVersion: "v1alpha1",
				Namespace: "t", Resource: "machineinstances", Subresource: "console", Name: "web.e7", ResourceRequest: true})
			if err != nil || (d == authorizer.DecisionAllow) != tt.want {
				t.Errorf("%s, %s: %v %v", who, verb, d, err)
			}
		}
	}
}

// TestCentralConsoleOpensOnlyConsoles: central's identity has no other right in a cell.
func TestCentralConsoleOpensOnlyConsoles(t *testing.T) {
	central := &user.DefaultInfo{Name: GroupCentralConsole, Groups: []string{GroupCentralConsole, user.AllAuthenticated}}
	for _, r := range []struct{ group, resource, sub string }{
		{"runtime.ectobase.dev", "machineinstances", ""}, {"runtime.ectobase.dev", "machineinstances", "status"},
		{"runtime.ectobase.dev", "hosts", ""}, {"runtime.ectobase.dev", "hosts", "console"}, {"runtime.ectobase.dev", "volumeattachments", ""},
		{"coordination.k8s.io", "leases", ""}, {"compute.ectobase.dev", "machineinstances", "console"},
	} {
		for _, verb := range []string{"get", "list", "watch", "create", "update", "patch", "delete"} {
			if d, _, _ := authorize(Options{}, authorizer.AttributesRecord{User: central, Verb: verb, APIGroup: r.group, Resource: r.resource, Subresource: r.sub, ResourceRequest: true}); d != authorizer.DecisionDeny {
				t.Errorf("%s %s/%s in %s: %v", verb, r.resource, r.sub, r.group, d)
			}
		}
	}
	for _, verb := range []string{"update", "patch", "delete", "list"} {
		if d, _, _ := authorize(Options{}, authorizer.AttributesRecord{User: central, Verb: verb, APIGroup: "runtime.ectobase.dev", Resource: "machineinstances", Subresource: "console", ResourceRequest: true}); d != authorizer.DecisionDeny {
			t.Errorf("%s of a console: %v", verb, d)
		}
	}
}

func TestValidateConsoleIdentities(t *testing.T) {
	for _, tt := range []struct {
		name   string
		groups []string
		ok     bool
	}{
		{GroupCentralConsole, []string{GroupCentralConsole}, true},
		{GroupCentralConsole, nil, false},
		{"alice", []string{GroupCentralConsole}, false},
		{GroupCentralConsole, []string{GroupCentralConsole, GroupCellAdmins}, false},
		{"system:provider:evpn", []string{GroupCellProviders, GroupCentralConsole}, false},
		{console.ServerName, nil, false},
		{console.ServerName, []string{GroupCellAdmins}, false},
	} {
		if err := ValidateIdentity(tt.name, tt.groups); (err == nil) != tt.ok {
			t.Errorf("%s in %v: %v", tt.name, tt.groups, err)
		}
	}
}
