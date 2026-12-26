// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package lifecycle

import (
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
)

// A volume that is being detached goes in a moment, and a live move waits for that. One that
// its host keeps makes it go offline.
func TestStuckGrant(t *testing.T) {
	now := time.Now()
	grant := func(name string, deleted time.Duration) client.Object {
		g := &runtimev1alpha1.VolumeAttachment{ObjectMeta: metav1.ObjectMeta{Name: name}}
		if deleted > 0 {
			at := metav1.NewTime(now.Add(-deleted))
			g.DeletionTimestamp = &at
		}
		return g
	}
	for name, tt := range map[string]struct {
		grants []client.Object
		want   string
	}{
		"none":                 {},
		"all are the VM's":     {grants: []client.Object{grant("disk", 0), grant("more", 0)}},
		"one is on its way":    {grants: []client.Object{grant("disk", 0), grant("more", time.Second)}},
		"its host does not go": {grants: []client.Object{grant("disk", 0), grant("more", time.Minute)}, want: "more"},
	} {
		got := ""
		if g := stuckGrant(tt.grants, now); g != nil {
			got = g.GetName()
		}
		if got != tt.want {
			t.Errorf("%s: %q, want %q", name, got, tt.want)
		}
	}
}
