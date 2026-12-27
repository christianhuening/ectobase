// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package policy

import (
	"strings"
	"testing"

	"k8s.io/apiserver/pkg/authentication/user"
)

func TestValidateIdentity(t *testing.T) {
	for _, tt := range []struct {
		name   string
		cn     string
		groups []string
		ok     bool
	}{
		{"hypervisor", "system:hypervisor:host-1", []string{GroupHypervisors}, true},
		{"admin", "alice", []string{GroupCellAdmins}, true},
		{"no groups", "alice", nil, true},
		{"hypervisor and controller groups", "system:hypervisor:host-1", []string{GroupHypervisors, GroupCellAgent}, false},
		{"cell-agent", "ectobase:cell-agent", []string{"ectobase:cell-agent"}, true},
		{"scheduler", "ectobase:cell-scheduler", []string{"ectobase:cell-scheduler"}, true},
		{"controller manager", "ectobase:cell-controller-manager", []string{"ectobase:cell-controller-manager"}, true},
		{"CN differs from its controller group", "ectobase:cell-agent", []string{"ectobase:cell-scheduler"}, false},
		{"two controller groups", "ectobase:cell-agent", []string{"ectobase:cell-agent", "ectobase:cell-scheduler"}, false},
		{"a controller group twice", "ectobase:cell-agent", []string{"ectobase:cell-agent", "ectobase:cell-agent"}, false},
		{"controller and admin", "ectobase:cell-agent", []string{"ectobase:cell-agent", "ectobase:cell-admins"}, false},
		{"controller and hypervisor", "system:hypervisor:h1", []string{"ectobase:cell-controller-manager", "ectobase:hypervisors"}, false},
		{"a host's certificate for live migration", "system:migration:h-a", []string{"ectobase:migration"}, false},
		{"its CN with an admin's group", "system:migration:h-a", []string{"ectobase:cell-admins"}, false},
		{"its group with an admin's", "alice", []string{"ectobase:cell-admins", "ectobase:migration"}, false},
		{"its group with a hypervisor's", "system:hypervisor:h-a", []string{"ectobase:hypervisors", "ectobase:migration"}, false},
		{"the retired group", "ectobase:cell-agent", []string{"ectobase:cell-controllers"}, false},
		{"the retired group with an admin", "alice", []string{"ectobase:cell-admins", "ectobase:cell-controllers"}, false},
		{"an admin", "alice", []string{"ectobase:cell-admins"}, true},
		// A controller's CN is its identity's alone: with any other groups
		// it is rejected, as a system:hypervisor: CN without its group is.
		{"a controller CN with the admin group", "ectobase:cell-agent", []string{"ectobase:cell-admins"}, false},
		{"a controller CN without groups", "ectobase:cell-scheduler", nil, false},
		{"a controller CN with a foreign group", "ectobase:cell-controller-manager", []string{"example:ops"}, false},
		{"the retired group's name as the CN", "ectobase:cell-controllers", []string{"ectobase:cell-admins"}, false},
		{"hypervisor and admin groups", "system:hypervisor:host-1", []string{GroupCellAdmins, GroupHypervisors}, false},
		{"hypervisor group twice", "system:hypervisor:host-1", []string{GroupHypervisors, GroupHypervisors}, false},
		{"hypervisor CN without the group", "system:hypervisor:host-1", []string{GroupCellAdmins}, false},
		{"hypervisor CN, no group at all", "system:hypervisor:host-1", nil, false},
		{"the group without a hypervisor CN", "host-1", []string{GroupHypervisors}, false},
		{"empty host", "system:hypervisor:", []string{GroupHypervisors}, false},
		{"upper case host", "system:hypervisor:Host-1", []string{GroupHypervisors}, false},
		{"dotted host", "system:hypervisor:a.b", []string{GroupHypervisors}, false},
		{"64 characters", "system:hypervisor:" + strings.Repeat("a", 64), []string{GroupHypervisors}, false},
		{"63 characters", "system:hypervisor:" + strings.Repeat("a", 63), []string{GroupHypervisors}, true},
	} {
		if err := ValidateIdentity(tt.cn, tt.groups); (err == nil) != tt.ok {
			t.Errorf("%s: ValidateIdentity(%q, %q) = %v, want ok=%v", tt.name, tt.cn, tt.groups, err, tt.ok)
		}
	}
}

func TestHypervisor(t *testing.T) {
	for _, tt := range []struct {
		u    user.Info
		host string
		ok   bool
	}{
		{&user.DefaultInfo{Name: "system:hypervisor:h", Groups: []string{GroupHypervisors, user.AllAuthenticated}}, "h", true},
		{&user.DefaultInfo{Name: "system:hypervisor:h", Groups: []string{GroupCellAdmins}}, "", false},
		{&user.DefaultInfo{Name: "ectobase:cell-agent", Groups: []string{GroupHypervisors}}, "", false},
		{nil, "", false},
	} {
		if host, ok := Hypervisor(tt.u); host != tt.host || ok != tt.ok {
			t.Errorf("Hypervisor(%v) = %q, %v", tt.u, host, ok)
		}
	}
}

// TestControllerIdentity: a user that carries a controller group or the
// retired one is a controller identity only when it is well-formed (CN =
// its one controller group, nothing else); otherwise it claims one and is
// none, so it is denied and never taken for an admin.
func TestControllerIdentity(t *testing.T) {
	for _, tt := range []struct {
		u      user.Info
		want   string
		claims bool
	}{
		{&user.DefaultInfo{Name: GroupCellAgent, Groups: []string{GroupCellAgent, user.AllAuthenticated}}, GroupCellAgent, true},
		{&user.DefaultInfo{Name: GroupCellScheduler, Groups: []string{GroupCellScheduler}}, GroupCellScheduler, true},
		{&user.DefaultInfo{Name: "alice", Groups: []string{GroupCellAgent, GroupCellAdmins, user.AllAuthenticated}}, "", true},
		{&user.DefaultInfo{Name: "alice", Groups: []string{GroupRetiredCellControllers, GroupCellAdmins}}, "", true},
		{&user.DefaultInfo{Name: GroupCellAgent, Groups: []string{GroupCellAgent, GroupCellAdmins}}, "", true},
		{&user.DefaultInfo{Name: GroupCellAgent, Groups: []string{GroupCellAgent, GroupCellScheduler}}, "", true},
		{&user.DefaultInfo{Name: "alice", Groups: []string{GroupCellAdmins, user.AllAuthenticated}}, "", false},
		{&user.DefaultInfo{Name: "system:hypervisor:h", Groups: []string{GroupHypervisors}}, "", false},
		{nil, "", false},
	} {
		if got, claims := ControllerIdentity(tt.u); got != tt.want || claims != tt.claims {
			t.Errorf("ControllerIdentity(%v) = %q, %v; want %q, %v", tt.u, got, claims, tt.want, tt.claims)
		}
	}
}

func TestController(t *testing.T) {
	for _, tt := range []struct {
		u    user.Info
		want string
	}{
		{&user.DefaultInfo{Name: GroupCellAgent, Groups: []string{GroupCellAgent, user.AllAuthenticated}}, GroupCellAgent},
		{&user.DefaultInfo{Name: GroupCellScheduler, Groups: []string{GroupCellScheduler, user.AllAuthenticated}}, GroupCellScheduler},
		{&user.DefaultInfo{Name: GroupCellControllerManager, Groups: []string{GroupCellControllerManager}}, GroupCellControllerManager},
		// The CN alone, or the group alone, is no controller.
		{&user.DefaultInfo{Name: GroupCellAgent, Groups: []string{user.AllAuthenticated}}, ""},
		{&user.DefaultInfo{Name: "alice", Groups: []string{GroupCellAgent}}, ""},
		{&user.DefaultInfo{Name: GroupCellAgent, Groups: []string{GroupCellScheduler}}, ""},
		{&user.DefaultInfo{Name: "ectobase:cell-agent", Groups: []string{GroupRetiredCellControllers}}, ""},
		{nil, ""},
	} {
		if got := Controller(tt.u); got != tt.want {
			t.Errorf("Controller(%v) = %q, want %q", tt.u, got, tt.want)
		}
	}
}

// TestElectionLease: each fenced role's token is checked against its own
// election Lease, named explicitly; any other identity has none.
func TestElectionLease(t *testing.T) {
	for id, want := range map[string]string{
		GroupCellScheduler:         LeaseScheduler,
		GroupCellControllerManager: LeaseControllerManager,
		GroupCellAgent:             LeaseCellAgent,
		GroupCellAdmins:            "",
		GroupHypervisors:           "",
		"":                         "",
	} {
		if got := ElectionLease(id); got != want {
			t.Errorf("ElectionLease(%q) = %q, want %q", id, got, want)
		}
	}
}
