// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package cellcontrollers

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	coordinationv1 "k8s.io/api/coordination/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"

	runtimeapi "github.com/ectobase/ectobase/api/runtime"
	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	"github.com/ectobase/ectobase/internal/cellserver/policy"
)

// TestCellAgent: the cell agent delivers unbound copies and owns their delivered
// fields (cell-controllers spec §5.4, plan B D-B3).
func TestCellAgent(t *testing.T) {
	p := testPlugin(hosts{"lost": lostHost("lost")})
	inst := instance()
	b := bound("a")
	identity := &runtimeapi.CellIdentity{ObjectMeta: metav1.ObjectMeta{Name: "local", UID: "ci"},
		Spec: runtimeapi.CellIdentitySpec{ComputeCellRef: runtimeapi.CellObjectReference{Name: "cell-a"}}}
	check(t, p, []row{
		// Creates: assignments and unbound places, grant copies without the host label.
		{"create a place", create(agent, inst), true},
		{"create an assignment", create(agent, with(inst, func(i *runtimeapi.MachineInstance) { i.Spec.Role = runtimeapi.RoleAssignment })), true},
		{"create an execution", create(agent, with(inst, func(i *runtimeapi.MachineInstance) { i.Spec.Role = runtimeapi.RoleExecution })), false},
		{"create the target of a live migration", create(agent, with(inst, func(i *runtimeapi.MachineInstance) { i.Spec.Role = runtimeapi.RoleMigrationTarget })), false},
		{"create an instance without a role", create(agent, with(inst, func(i *runtimeapi.MachineInstance) { i.Spec.Role = "" })), false},
		{"create with spec.hostRef", create(agent, with(inst, func(i *runtimeapi.MachineInstance) {
			i.Spec.HostRef = &runtimeapi.HostReference{Name: "a", UID: "host-uid", Generation: "x"}
		})), false},
		{"create with the host label", create(agent, with(inst, func(i *runtimeapi.MachineInstance) { i.Labels[runtimev1alpha1.LabelHost] = "a" })), false},
		{"create with the rejected-hosts annotation", create(agent, with(inst, func(i *runtimeapi.MachineInstance) {
			i.Annotations = map[string]string{runtimev1alpha1.AnnotationRejectedHosts: "a"}
		})), false},
		{"create with the computelet's finalizer", create(agent, with(inst, func(i *runtimeapi.MachineInstance) {
			i.Finalizers = []string{runtimev1alpha1.FinalizerComputelet}
		})), false},
		{"create with a status condition", create(agent, with(inst, func(i *runtimeapi.MachineInstance) {
			i.Status.Conditions = []metav1.Condition{cond(runtimev1alpha1.ConditionHostScheduled, metav1.ConditionTrue, "Scheduled")}
		})), false},
		{"create a grant copy", create(agent, netGrant("")), true},
		{"create a volume grant copy", create(agent, volGrant("")), true},
		{"create a volume grant copy with an authorization", create(agent, with(volGrant(""), func(g *runtimeapi.VolumeAttachment) {
			g.Status.Authorization = &runtimeapi.VolumeAuthorization{BindingRevision: 1}
		})), false},
		{"create a grant copy with the host label", create(agent, netGrant("a")), false},
		{"create a volume grant copy with the host label", create(agent, volGrant("a")), false},
		{"create a grant copy with a network binding", create(agent, with(netGrant(""), func(g *runtimeapi.NetworkAttachment) {
			g.Status.Binding = &runtimeapi.NetworkBinding{Data: []byte("a"), Epoch: 1}
		})), false},
		{"create, owning spec.hostRef", create(agent, with(inst, func(i *runtimeapi.MachineInstance) {
			i.ManagedFields = []metav1.ManagedFieldsEntry{managed("ectobase-cell-agent", "", `{"f:spec":{"f:epoch":{},"f:hostRef":{"f:name":{}}}}`)}
		})), false},
		{"create, owning its spec and labels", create(agent, with(inst, func(i *runtimeapi.MachineInstance) {
			i.ManagedFields = []metav1.ManagedFieldsEntry{managed("ectobase-cell-agent", "",
				`{"f:metadata":{"f:labels":{"f:runtime.ectobase.dev/central-uid":{},"f:runtime.ectobase.dev/cell":{}}},"f:spec":{"f:epoch":{},"f:class":{"f:name":{}}}}`)}
		})), true},

		// Updates of an instance copy: its spec and delivered metadata.
		{"update spec.class", update(agent, "", with(b, func(i *runtimeapi.MachineInstance) { i.Spec.Class.Name = "large" }), b), true},
		{"update spec.power and a label", update(agent, "", with(b, func(i *runtimeapi.MachineInstance) {
			i.Spec.Power = runtimeapi.PowerOff
			i.Labels["x"] = "y"
		}), b), true},
		{"update spec.hostRef", update(agent, "", with(b, func(i *runtimeapi.MachineInstance) { i.Spec.HostRef.Name = "b" }), b), false},
		{"clear spec.hostRef", update(agent, "", with(b, func(i *runtimeapi.MachineInstance) { i.Spec.HostRef = nil }), b), false},
		{"remove the host label", update(agent, "", with(b, func(i *runtimeapi.MachineInstance) { delete(i.Labels, runtimev1alpha1.LabelHost) }), b), false},
		{"set the rejected-hosts annotation", update(agent, "", with(b, func(i *runtimeapi.MachineInstance) {
			i.Annotations = map[string]string{runtimev1alpha1.AnnotationRejectedHosts: "a"}
		}), b), false},
		{"an apply that co-owns spec.hostRef", update(agent, "", with(b, func(i *runtimeapi.MachineInstance) {
			i.ManagedFields = []metav1.ManagedFieldsEntry{managed("ectobase-cell-agent", "", `{"f:spec":{"f:hostRef":{"f:name":{}}}}`)}
		}), b), false},
		{"an apply that co-owns the host label", update(agent, "", with(b, func(i *runtimeapi.MachineInstance) {
			i.ManagedFields = []metav1.ManagedFieldsEntry{managed("ectobase-cell-agent", "", `{"f:metadata":{"f:labels":{"f:runtime.ectobase.dev/host":{}}}}`)}
		}), b), false},
		{"an apply that drops the scheduler's ownership", update(agent, "", b, with(b, func(i *runtimeapi.MachineInstance) {
			i.ManagedFields = []metav1.ManagedFieldsEntry{managed("ectobase-hostscheduler", "", `{"f:metadata":{"f:labels":{"f:runtime.ectobase.dev/host":{}}},"f:spec":{"f:hostRef":{"f:name":{}}}}`)}
		})), false},
		{"an apply owning the spec it delivers", update(agent, "", with(b, func(i *runtimeapi.MachineInstance) {
			i.Spec.Class.Name = "large"
			i.ManagedFields = []metav1.ManagedFieldsEntry{managed("ectobase-cell-agent", "", `{"f:spec":{"f:class":{"f:name":{}},"f:interfaces":{}}}`)}
		}), b), true},
		{"add the computelet's finalizer", update(agent, "", with(b, func(i *runtimeapi.MachineInstance) {
			i.Finalizers = []string{runtimev1alpha1.FinalizerComputelet}
		}), b), false},
		{"remove the computelet's finalizer", update(agent, "", b, with(b, func(i *runtimeapi.MachineInstance) {
			i.Finalizers = []string{runtimev1alpha1.FinalizerComputelet}
		})), false},
		{"an instance copy's status", update(agent, "status", with(b, func(i *runtimeapi.MachineInstance) {
			i.Status.Conditions = []metav1.Condition{cond(runtimev1alpha1.ConditionRecoveryRequested, metav1.ConditionTrue, runtimev1alpha1.ReasonHostLost)}
		}), b), false},
		{"an instance copy's status, unchanged", update(agent, "status", b, b), true},

		// Grant copies.
		{"update a grant copy's spec", update(agent, "", with(netGrant("a"), func(g *runtimeapi.NetworkAttachment) { g.Spec.Epoch = 2 }), netGrant("a")), true},
		{"remove a grant copy's host label", update(agent, "", netGrant(""), netGrant("a")), false},
		{"set a grant copy's host label", update(agent, "", netGrant("a"), netGrant("")), false},
		{"remove a volume grant copy's host label", update(agent, "", volGrant(""), volGrant("a")), false},
		{"a NetworkAttachment's status.binding", update(agent, "status", with(netGrant("a"), func(g *runtimeapi.NetworkAttachment) {
			g.Status.Binding = &runtimeapi.NetworkBinding{Data: []byte("a"), Epoch: 1}
		}), netGrant("a")), false},
		{"a NetworkAttachment's status.context and phase", update(agent, "status", with(netGrant("a"), func(g *runtimeapi.NetworkAttachment) {
			g.Status.Context = []byte("new")
			g.Status.Phase = runtimeapi.GrantPhasePending
		}), netGrant("a")), true},
		{"a NetworkAttachment's status, co-owning status.binding", update(agent, "status", with(netGrant("a"), func(g *runtimeapi.NetworkAttachment) {
			g.ManagedFields = []metav1.ManagedFieldsEntry{managed("ectobase-cell-agent", "status", `{"f:status":{"f:binding":{"f:node":{}}}}`)}
		}), netGrant("a")), false},
		{"a VolumeAttachment's status.context", update(agent, "status", with(volGrant("a"), func(g *runtimeapi.VolumeAttachment) {
			g.Status.Context = []byte("rotated")
		}), volGrant("a")), true},
		{"a VolumeAttachment's status.hostBinding", update(agent, "status", with(volGrant("a"), func(g *runtimeapi.VolumeAttachment) {
			g.Status.HostBinding = &runtimeapi.HostBinding{HostRef: runtimeapi.HostReference{Name: "a", UID: "h-a", Generation: "x"}, Revision: 1}
		}), volGrant("a")), false},
		{"a VolumeAttachment's status.handover", update(agent, "status", with(volGrant("a"), func(g *runtimeapi.VolumeAttachment) {
			g.Status.Handover = &runtimeapi.VolumeHandover{Source: runtimeapi.HandoverReleased}
		}), volGrant("a")), false},
		{"a VolumeAttachment's status.promotedEpoch", update(agent, "status", with(volGrant("a"), func(g *runtimeapi.VolumeAttachment) {
			g.Status.PromotedEpoch = 1
		}), volGrant("a")), false},
		{"a VolumeAttachment's status.authorization", update(agent, "status", with(volGrant("a"), func(g *runtimeapi.VolumeAttachment) {
			g.Status.Authorization = &runtimeapi.VolumeAuthorization{BindingRevision: 1}
		}), volGrant("a")), false},
		{"a NetworkAttachment's status.hostBinding", update(agent, "status", with(netGrant("a"), func(g *runtimeapi.NetworkAttachment) {
			g.Status.HostBinding = &runtimeapi.HostBinding{HostRef: runtimeapi.HostReference{Name: "a", UID: "h-a", Generation: "x"}, Revision: 1}
		}), netGrant("a")), false},
		{"a NetworkAttachment's status.promotedEpoch and committedEpoch", update(agent, "status", with(netGrant("a"), func(g *runtimeapi.NetworkAttachment) {
			g.Status.PromotedEpoch, g.Status.CommittedEpoch = 1, 1
		}), netGrant("a")), false},
		{"add the computelet's finalizer to a grant copy", update(agent, "", with(netGrant("a"), func(g *runtimeapi.NetworkAttachment) {
			g.Finalizers = []string{runtimev1alpha1.FinalizerComputelet}
		}), netGrant("a")), false},
		{"release a network grant copy of a gone Host", update(agent, "", with(netGrant("gone"), leaving, released), with(netGrant("gone"), leaving, holding)), false},
		{"release one that is not being deleted", update(agent, "", with(netGrant("gone"), released), with(netGrant("gone"), holding)), false},
		{"release a network grant copy of a Lost Host", update(agent, "", with(netGrant("lost"), leaving, released), with(netGrant("lost"), leaving, holding)), false},
		{"release a network grant copy of a gone Host, and unlabel it", update(agent, "", with(netGrant(""), leaving, released), with(netGrant("gone"), leaving, holding)), false},
		{"release a network grant of the cell's own", update(agent, "", with(withdrawn("gone"), released), with(withdrawn("gone"), holding)), false},
		{"release a volume grant copy of a gone Host", update(agent, "", with(volGrant("gone"), released), with(volGrant("gone"), holding)), false},
		{"remove the computelet's finalizer from a grant copy", update(agent, "", volGrant("a"), with(volGrant("a"), func(g *runtimeapi.VolumeAttachment) {
			g.Finalizers = []string{runtimev1alpha1.FinalizerComputelet}
		})), false},

		// A volume grant copy carries the cell agent's own finalizer; the
		// release statements are its hosts'.
		{"create a volume grant copy with its own finalizer", create(agent, with(volGrant(""), func(g *runtimeapi.VolumeAttachment) {
			g.Finalizers = []string{runtimev1alpha1.FinalizerCellAgent}
		})), true},
		{"add its finalizer to a volume grant copy", update(agent, "", with(volGrant("a"), func(g *runtimeapi.VolumeAttachment) {
			g.Finalizers = []string{runtimev1alpha1.FinalizerComputelet, runtimev1alpha1.FinalizerCellAgent}
		}), with(volGrant("a"), func(g *runtimeapi.VolumeAttachment) { g.Finalizers = []string{runtimev1alpha1.FinalizerComputelet} })), true},
		{"drop its finalizer from a released volume grant copy", update(agent, "", with(volGrant("a"), func(g *runtimeapi.VolumeAttachment) {
			g.Annotations = map[string]string{runtimev1alpha1.ReleaseStatementKey(1): "x"}
		}), with(volGrant("a"), func(g *runtimeapi.VolumeAttachment) {
			g.Annotations = map[string]string{runtimev1alpha1.ReleaseStatementKey(1): "x"}
			g.Finalizers = []string{runtimev1alpha1.FinalizerCellAgent}
		})), true},
		{"drop its finalizer and the computelet's", update(agent, "", volGrant("a"), with(volGrant("a"), func(g *runtimeapi.VolumeAttachment) {
			g.Finalizers = []string{runtimev1alpha1.FinalizerComputelet, runtimev1alpha1.FinalizerCellAgent}
		})), false},
		{"write a volume grant copy's release statement", update(agent, "", with(volGrant("a"), func(g *runtimeapi.VolumeAttachment) {
			g.Annotations = map[string]string{runtimev1alpha1.ReleaseStatementKey(1): "x"}
		}), volGrant("a")), false},
		{"remove a volume grant copy's release statement", update(agent, "", volGrant("a"), with(volGrant("a"), func(g *runtimeapi.VolumeAttachment) {
			g.Annotations = map[string]string{runtimev1alpha1.ReleaseStatementKey(1): "x"}
		})), false},

		// Deletes of copies, and nothing else.
		{"delete an instance copy", del(agent, b), true},
		{"delete a grant copy", del(agent, netGrant("a")), true},
		{"delete a volume grant copy", del(agent, volGrant("")), true},
		{"delete a Host", del(agent, &runtimeapi.Host{ObjectMeta: metav1.ObjectMeta{Name: "a"}}), false},
		{"delete the CellIdentity", del(agent, identity), false},
		{"delete its election Lease", del(agent, electionLease(policy.LeaseCellAgent)), false},

		// Hosts: read only.
		{"a Host's status", update(agent, "status", &runtimeapi.Host{ObjectMeta: metav1.ObjectMeta{Name: "a", Labels: map[string]string{"x": "y"}}},
			&runtimeapi.Host{ObjectMeta: metav1.ObjectMeta{Name: "a"}}), false},

		// The CellIdentity: created once, its status.
		{"create the CellIdentity", create(agent, identity), true},
		{"change the CellIdentity's spec", update(agent, "", with(identity, func(c *runtimeapi.CellIdentity) {
			c.Spec.ComputeCellRef.Name = "cell-b"
		}), identity), false},
		{"label the CellIdentity", update(agent, "", with(identity, func(c *runtimeapi.CellIdentity) {
			c.Labels = map[string]string{"x": "y"}
		}), identity), false},
		{"the CellIdentity's status", update(agent, "status", with(identity, func(c *runtimeapi.CellIdentity) {
			c.Status.Registration = runtimeapi.CellRegistrationState("Confirmed")
		}), identity), true},
		{"the CellIdentity's status, changing its spec", update(agent, "status", with(identity, func(c *runtimeapi.CellIdentity) {
			c.Spec.ComputeCellRef.Name = "cell-b"
		}), identity), false},

		// Its election Lease, and the one that says that central answers.
		{"create the Lease of its contact with central", create(agent, electionLease(policy.LeaseCellAgentCentral)), true},
		{"renew the Lease of its contact with central", update(agent, "", with(electionLease(policy.LeaseCellAgentCentral), func(l *coordinationv1.Lease) {
			l.Spec.RenewTime = ptr.To(metav1.NowMicro())
		}), electionLease(policy.LeaseCellAgentCentral)), true},
		{"delete the Lease of its contact with central", del(agent, electionLease(policy.LeaseCellAgentCentral)), false},
		{"create its election Lease", create(agent, electionLease(policy.LeaseCellAgent)), true},
		{"renew its election Lease", update(agent, "", with(electionLease(policy.LeaseCellAgent), func(l *coordinationv1.Lease) {
			l.Spec.HolderIdentity = ptr.To("pod-2")
		}), electionLease(policy.LeaseCellAgent)), true},
		{"create the scheduler's election Lease", create(agent, electionLease(policy.LeaseScheduler)), false},
		{"create the controller manager's progress Lease", create(agent, electionLease(policy.LeaseControllerManagerProgress)), false},
		{"create its election Lease in the host Lease namespace", create(agent, with(electionLease(policy.LeaseCellAgent), func(l *coordinationv1.Lease) {
			l.Namespace = runtimev1alpha1.DefaultHostLeaseNamespace
		})), false},
		{"a host's Lease", update(agent, "", with(electionLease("a"), func(l *coordinationv1.Lease) {
			l.Namespace = runtimev1alpha1.DefaultHostLeaseNamespace
		}), with(electionLease("a"), func(l *coordinationv1.Lease) { l.Namespace = runtimev1alpha1.DefaultHostLeaseNamespace })), false},
	})
}

// jsonFields are the JSON names of the fields of the struct type t.
func jsonFields(t reflect.Type) []string {
	var out []string
	for f := range t.Fields() {
		if name, _, _ := strings.Cut(f.Tag.Get("json"), ","); name != "" && name != "-" {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// TestCellAgentPathsCoverTheTypes fails when a field is added to a type whose
// fields the ownership lists of the cell agent and the providers name one by one: the new field must be
// placed in its list, or among the excluded fields, deliberately.
func TestCellAgentPathsCoverTheTypes(t *testing.T) {
	for _, tt := range []struct {
		typ      any
		listed   []string
		excluded []string
	}{
		{runtimev1alpha1.MachineInstanceSpec{}, instanceSpecFields, []string{"hostRef", "assignmentRef"}},
		{runtimev1alpha1.NetworkAttachmentSpec{}, networkSpecFields, []string{"assignmentRef"}},
		{runtimev1alpha1.VolumeAttachmentSpec{}, volumeSpecFields, []string{"assignmentRef"}},
		{runtimev1alpha1.NetworkAttachmentStatus{}, networkStatusFields,
			[]string{"binding", "hostBinding", "promotedEpoch", "committedEpoch", "committedBinding"}},
		{runtimev1alpha1.VolumeAttachmentStatus{}, volumeStatusFields, []string{"promotedEpoch", "handover", "authorization", "hostBinding"}},
		{runtimev1alpha1.NetworkAttachmentStatus{}, networkAnswerFields, []string{"binding", "hostBinding"}},
		{runtimev1alpha1.VolumeAttachmentStatus{}, volumeAnswerFields, []string{"hostBinding"}},
	} {
		typ := reflect.TypeOf(tt.typ)
		got := slices.Sorted(slices.Values(slices.Concat(tt.listed, tt.excluded)))
		if want := jsonFields(typ); !slices.Equal(got, want) {
			t.Errorf("%s: the lists name %v, the type has %v", typ.Name(), got, want)
		}
	}
}
