// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package scenarios

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/watch"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	"github.com/ectobase/ectobase/pkg/sim"
)

// A server can accept a watch and then answer it with an Expired event.
// A Fence created and deleted as soon as the watch seems back must count.
func TestAFenceJustAfterTheWatchResumes(t *testing.T) {
	for name, resume := range map[string]reconnect{
		"first resume expires":                  {},
		"watch refused":                         {refused: true},
		"two expired positions":                 {older: true},
		"only the middle list can replay it":    {older: true, ends: true},
		"stream ends before it sends the Fence": {ends: true},
		"history available":                     {bookmark: "23"},
		"part of the history arrives":           {bookmark: "18", ends: true},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fenceAfterRestart(t, resume)
			})
		})
	}
}

type reconnect struct {
	refused, older, ends bool
	bookmark             string
}

func fenceAfterRestart(t *testing.T, resume reconnect) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	type request struct {
		at     string
		stream *watch.RaceFreeFakeWatcher
	}
	calls := make(chan request, 1)
	current := "10"
	api := interceptor.NewClient(nil, interceptor.Funcs{
		List: func(_ context.Context, _ client.WithWatch, l client.ObjectList, _ ...client.ListOption) error {
			l.SetResourceVersion(current)
			if current == "20" {
				l.(*runtimev1alpha1.FenceList).Items = []runtimev1alpha1.Fence{{
					ObjectMeta: metav1.ObjectMeta{Name: "db.e1.vm", Namespace: "scenario", UID: "db", ResourceVersion: "19"},
					Spec:       runtimev1alpha1.FenceSpec{Reason: runtimev1alpha1.FenceReasonManual},
				}}
			}
			return nil
		},
		Watch: func(_ context.Context, _ client.WithWatch, _ client.ObjectList, opts ...client.ListOption) (watch.Interface, error) {
			if current == "15" && resume.refused {
				current = "20"
				return nil, apierrors.NewServiceUnavailable("central restarts between list and watch")
			}
			w := watch.NewRaceFreeFake()
			calls <- request{new(client.ListOptions).ApplyOptions(opts).AsListOptions().ResourceVersion, w}
			return w, nil
		},
	})
	b := &books{fences: map[types.UID]string{}, last: map[types.UID]*runtimev1alpha1.Fence{}, blind: map[string]error{}}
	w := &world{ns: "scenario", env: &sim.Env{}}
	if err := w.watchFences(ctx, b, "central", api); err != nil {
		t.Fatal(err)
	}
	first := <-calls
	current = "20"
	if resume.older || resume.refused {
		current = "15"
	}
	first.stream.Stop()
	if resume.older {
		brief := <-calls
		current = "20"
		brief.stream.Stop()
	}
	again := <-calls
	defer again.stream.Stop()
	synctest.Wait()
	if again.at != "10" {
		t.Fatalf("resume from %s, want the earlier history at 10", again.at)
	}
	if err := b.blind["central"]; err != nil {
		t.Fatalf("the watch has not recovered: %v", err)
	}
	if len(b.fences) != 0 {
		t.Fatal("the recovery list ran ahead of the watch")
	}
	if resume.bookmark != "" {
		again.stream.Action(watch.Bookmark, &runtimev1alpha1.Fence{
			ObjectMeta: metav1.ObjectMeta{ResourceVersion: resume.bookmark},
		})
	}
	expired := &apierrors.NewResourceExpired("central restarted").ErrStatus
	if resume.bookmark == "23" {
		// Never rewind to a list earlier than the last bookmark.
		current = "24"
		again.stream.Stop()
		next := <-calls
		defer next.stream.Stop()
		if next.at != "23" || len(b.fences) != 0 {
			t.Fatalf("resume from %s with %v, want the bookmark at 23 and no list entries", next.at, b.fences)
		}
		next.stream.Error(expired)
		fresh := <-calls
		defer fresh.stream.Stop()
		if fresh.at != "24" || len(b.fences) != 0 {
			t.Fatalf("fell back to %s with %v, want the list after the bookmark", fresh.at, b.fences)
		}
		return
	}

	// Central can replay from 20. The Fence appears at 21 and
	// goes at 22. A list made now is empty.
	current = "22"
	if resume.ends {
		again.stream.Stop()
		again = <-calls
		defer again.stream.Stop()
		if resume.bookmark != "" && again.at != resume.bookmark {
			t.Fatalf("watch from %s, want the last bookmark at %s", again.at, resume.bookmark)
		}
	}
	again.stream.Error(expired)
	next := <-calls
	defer next.stream.Stop()
	if resume.older {
		if next.at != "15" {
			t.Fatalf("watch from %s, want the first recovery list at 15", next.at)
		}
		next.stream.Error(expired)
		next = <-calls
		defer next.stream.Stop()
	}
	if next.at != "20" {
		t.Fatalf("watch from %s, want the last list before recovery at 20", next.at)
	}
	if b.fences["db"] == "" {
		t.Fatal("missed the Fence in the recovery list")
	}
	f := &runtimev1alpha1.Fence{
		ObjectMeta: metav1.ObjectMeta{Name: "vm.e1.vm", Namespace: w.ns, UID: "f", ResourceVersion: "21"},
		Spec:       runtimev1alpha1.FenceSpec{Reason: runtimev1alpha1.FenceReasonManual},
	}
	next.stream.Add(f)
	gone := f.DeepCopy()
	gone.ResourceVersion = "22"
	next.stream.Delete(gone)
	synctest.Wait()
	if err := b.nobodyCutOff(nil, 0, w); err == nil || !strings.Contains(err.Error(), "central: Fence vm.e1.vm: Manual") {
		t.Fatalf("want the leaked Fence, got %v", err)
	}
}
