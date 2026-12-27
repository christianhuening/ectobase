// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package policy

import (
	"context"
	"testing"

	"k8s.io/apiserver/pkg/authentication/user"
	"k8s.io/apiserver/pkg/authorization/authorizer"
)

func TestAuthorize(t *testing.T) {
	admin := &user.DefaultInfo{Name: "op", Groups: []string{GroupCellAdmins, user.AllAuthenticated}}
	agent := &user.DefaultInfo{Name: GroupCellAgent, Groups: []string{GroupCellAgent, user.AllAuthenticated}}
	retired := &user.DefaultInfo{Name: "ectobase:cell-agent", Groups: []string{GroupRetiredCellControllers, user.AllAuthenticated}}
	host := &user.DefaultInfo{Name: "system:hypervisor:a", Groups: []string{GroupHypervisors, user.AllAuthenticated}}
	mixed := &user.DefaultInfo{Name: "system:hypervisor:a", Groups: []string{GroupHypervisors, GroupCellAdmins, user.AllAuthenticated}}
	// Mixed identities whose CN is no controller's (authentication rejects
	// them): denied, never taken for an admin.
	cellAgentAdmin := &user.DefaultInfo{Name: "alice", Groups: []string{GroupCellAgent, GroupCellAdmins, user.AllAuthenticated}}
	retiredAdmin := &user.DefaultInfo{Name: "alice", Groups: []string{GroupRetiredCellControllers, GroupCellAdmins, user.AllAuthenticated}}
	viewer := &user.DefaultInfo{Name: "prometheus", Groups: []string{GroupCellViewers, user.AllAuthenticated}}
	nobody := &user.DefaultInfo{Name: "nobody", Groups: []string{user.AllAuthenticated}}
	anon := &user.DefaultInfo{Name: user.Anonymous, Groups: []string{user.AllUnauthenticated}}
	// A certificate with CN system:anonymous is no anonymous request, but the
	// policy gives that name the health paths only, whatever its groups.
	anonCert := &user.DefaultInfo{Name: user.Anonymous, Groups: []string{GroupCellAdmins, user.AllAuthenticated}}
	imp := func(u user.Info, verb, resource, name string) authorizer.AttributesRecord {
		return authorizer.AttributesRecord{User: u, Verb: verb, Resource: resource, Name: name, ResourceRequest: true}
	}
	res := func(u user.Info, verb, group, resource string) authorizer.AttributesRecord {
		return authorizer.AttributesRecord{User: u, Verb: verb, APIGroup: group, Resource: resource, ResourceRequest: true}
	}
	path := func(u user.Info, verb, p string) authorizer.AttributesRecord {
		return authorizer.AttributesRecord{User: u, Verb: verb, Path: p}
	}
	for name, tc := range map[string]struct {
		a    authorizer.AttributesRecord
		want authorizer.Decision
	}{
		"admin anything":                       {res(admin, "delete", "coordination.k8s.io", "leases"), authorizer.DecisionAllow},
		"cell agent runtime":                   {res(agent, "patch", "runtime.ectobase.dev", "machineinstances"), authorizer.DecisionAllow},
		"cell agent leases, unnamed":           {res(agent, "update", "coordination.k8s.io", "leases"), authorizer.DecisionDeny},
		"retired controllers":                  {res(retired, "get", "runtime.ectobase.dev", "machineinstances"), authorizer.DecisionDeny},
		"retired controllers configuration":    {res(retired, "get", "runtime.ectobase.dev", "cellconfigurations"), authorizer.DecisionDeny},
		"cell agent group and admin, CN alice": {res(cellAgentAdmin, "get", "runtime.ectobase.dev", "machineinstances"), authorizer.DecisionDeny},
		"retired group and admin":              {res(retiredAdmin, "delete", "coordination.k8s.io", "leases"), authorizer.DecisionDeny},
		"cell agent reads the configuration":   {res(agent, "get", "runtime.ectobase.dev", "cellconfigurations"), authorizer.DecisionAllow},
		"cell agent watches the configuration": {res(agent, "watch", "runtime.ectobase.dev", "cellconfigurations"), authorizer.DecisionAllow},
		"cell agent writes no configuration":   {res(agent, "update", "runtime.ectobase.dev", "cellconfigurations"), authorizer.DecisionDeny},
		"cell agent creates no configuration":  {res(agent, "create", "runtime.ectobase.dev", "cellconfigurations"), authorizer.DecisionDeny},
		"cell agent deletes no configuration":  {res(agent, "delete", "runtime.ectobase.dev", "cellconfigurations"), authorizer.DecisionDeny},
		"admin writes the configuration":       {res(admin, "update", "runtime.ectobase.dev", "cellconfigurations"), authorizer.DecisionAllow},
		"hypervisor reads no configuration":    {res(host, "get", "runtime.ectobase.dev", "cellconfigurations"), authorizer.DecisionDeny},
		"cell agent other group":               {res(agent, "get", "", "secrets"), authorizer.DecisionDeny},
		"hypervisor runtime get":               {res(host, "get", "runtime.ectobase.dev", "machineinstances"), authorizer.DecisionAllow},
		"hypervisor+admin is no admin":         {res(mixed, "get", "runtime.ectobase.dev", "machineinstances"), authorizer.DecisionDeny},
		"viewer metrics":                       {path(viewer, "get", "/metrics"), authorizer.DecisionAllow},
		"viewer readyz":                        {path(viewer, "get", "/readyz"), authorizer.DecisionAllow},
		"viewer other path":                    {path(viewer, "get", "/debug/pprof/"), authorizer.DecisionNoOpinion},
		"viewer gets":                          {res(viewer, "get", "runtime.ectobase.dev", "machineinstances"), authorizer.DecisionAllow},
		"viewer lists":                         {res(viewer, "list", "coordination.k8s.io", "leases"), authorizer.DecisionAllow},
		"viewer watches":                       {res(viewer, "watch", "runtime.ectobase.dev", "hosts"), authorizer.DecisionAllow},
		"viewer no volume attachment":          {res(viewer, "get", "runtime.ectobase.dev", "volumeattachments"), authorizer.DecisionDeny},
		"viewer lists no volume attachment":    {res(viewer, "list", "runtime.ectobase.dev", "volumeattachments"), authorizer.DecisionDeny},
		"viewer writes nothing":                {res(viewer, "patch", "runtime.ectobase.dev", "machineinstances"), authorizer.DecisionNoOpinion},
		"viewer deletes nothing":               {res(viewer, "delete", "runtime.ectobase.dev", "hosts"), authorizer.DecisionNoOpinion},
		"nobody metrics":                       {path(nobody, "get", "/metrics"), authorizer.DecisionNoOpinion},
		"authenticated discovery":              {path(nobody, "get", "/apis"), authorizer.DecisionAllow},
		"authenticated group disc.":            {path(nobody, "get", "/apis/runtime.ectobase.dev/v1alpha1"), authorizer.DecisionAllow},
		"authenticated openapi":                {path(nobody, "get", "/openapi/v3"), authorizer.DecisionAllow},
		"authenticated version":                {path(nobody, "get", "/version"), authorizer.DecisionAllow},
		"authenticated resources":              {res(nobody, "list", "runtime.ectobase.dev", "hosts"), authorizer.DecisionNoOpinion},
		"anonymous readyz":                     {path(anon, "get", "/readyz"), authorizer.DecisionAllow},
		"anonymous livez":                      {path(anon, "get", "/livez"), authorizer.DecisionAllow},
		"anonymous healthz":                    {path(anon, "get", "/healthz"), authorizer.DecisionAllow},
		"anonymous readyz sub-check":           {path(anon, "get", "/readyz/etcd"), authorizer.DecisionNoOpinion},
		"anonymous post readyz":                {path(anon, "post", "/readyz"), authorizer.DecisionNoOpinion},
		"anonymous head readyz":                {path(anon, "head", "/readyz"), authorizer.DecisionNoOpinion},
		"anonymous discovery":                  {path(anon, "get", "/apis"), authorizer.DecisionNoOpinion},
		"hypervisor discovery":                 {path(host, "get", "/apis"), authorizer.DecisionAllow},
		"hypervisor group discovery":           {path(host, "get", "/apis/runtime.ectobase.dev/v1alpha1"), authorizer.DecisionAllow},
		"anonymous-CN cert readyz":             {path(anonCert, "get", "/readyz"), authorizer.DecisionAllow},
		"anonymous-CN cert discovery":          {path(anonCert, "get", "/apis"), authorizer.DecisionNoOpinion},
		"anonymous-CN cert resources":          {res(anonCert, "list", "runtime.ectobase.dev", "hosts"), authorizer.DecisionNoOpinion},
		"admin impersonates a group":           {imp(admin, "impersonate", "groups", "system:masters"), authorizer.DecisionDeny},
		"admin impersonates a user":            {imp(admin, "impersonate", "users", "bob"), authorizer.DecisionDeny},
		"admin constrained imperson.":          {imp(admin, "impersonate:user-info", "users", "bob"), authorizer.DecisionDeny},
		"admin impersonate-on":                 {imp(admin, "impersonate-on:user-info:list", "hosts", ""), authorizer.DecisionDeny},
		"cell agent impersonates":              {imp(agent, "impersonate", "users", "bob"), authorizer.DecisionDeny},
		"hypervisor impersonates":              {imp(host, "impersonate", "users", "system:hypervisor:b"), authorizer.DecisionDeny},
	} {
		t.Run(name, func(t *testing.T) {
			got, _, err := Authorizer(Options{HostLeaseNamespace: "ectobase-system"}).Authorize(context.Background(), tc.a)
			if err != nil || got != tc.want {
				t.Fatalf("got %v, %v; want %v", got, err, tc.want)
			}
		})
	}
}

func TestHealthPathsIsACopy(t *testing.T) {
	HealthPaths()[0] = "/apis"
	if HealthPaths()[0] != "/livez" {
		t.Fatal("HealthPaths shares its backing array")
	}
}
