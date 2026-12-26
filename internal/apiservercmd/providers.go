// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package apiservercmd

import (
	"context"
	"slices"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	runtimeapi "github.com/ectobase/ectobase/api/runtime"
	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	storagev1alpha1 "github.com/ectobase/ectobase/api/storage/v1alpha1"
	"github.com/ectobase/ectobase/client-go/clientset/versioned"
	"github.com/ectobase/ectobase/internal/admission/providerprincipal"
)

// providerLookup is ProviderWrites' lookup through the loopback client:
// every read without a resourceVersion, from etcd, never a cache, so a
// replaced registration or a recreated provider object is seen at once.
type providerLookup struct{ cs versioned.Interface }

func (l providerLookup) VolumePool(ctx context.Context, name string) (*providerprincipal.Registration, error) {
	p, err := l.cs.StorageV1alpha1().VolumePools().Get(ctx, name, metav1.GetOptions{})
	switch {
	case apierrors.IsNotFound(err):
		return nil, nil
	case err != nil:
		return nil, err
	}
	r := &providerprincipal.Registration{UID: p.UID}
	if ref := p.Spec.IdentityRef; ref != nil {
		r.Identity = &providerprincipal.Identity{Name: ref.Name, UID: ref.UID}
	}
	return r, nil
}

func (l providerLookup) NetworkPlugin(ctx context.Context, name string) (*providerprincipal.Registration, error) {
	p, err := l.cs.NetworkingV1alpha1().NetworkPlugins().Get(ctx, name, metav1.GetOptions{})
	switch {
	case apierrors.IsNotFound(err):
		return nil, nil
	case err != nil:
		return nil, err
	}
	ref := p.Spec.IdentityRef
	return &providerprincipal.Registration{UID: p.UID, Identity: &providerprincipal.Identity{Name: ref.Name, UID: ref.UID}}, nil
}

// Obligations names a Fence that lists the provider as an enforcer, and a
// grant it serves: a VolumeAttachment labelled with the pool, a
// NetworkAttachment of the plugin. It is asked when a guarantee is withdrawn or a
// provider's object deleted. Both are rare, and no selector finds a Fence by an
// enforcer, so that list is whole.
func (l providerLookup) Obligations(ctx context.Context, kind runtimeapi.ProviderKind, name string) ([]string, error) {
	rt := l.cs.RuntimeV1alpha1()
	enforcer, selector := name, runtimev1alpha1.LabelProvider+"="+name
	if kind == runtimeapi.ProviderVolumePool {
		enforcer, selector = runtimev1alpha1.VolumePoolEnforcer(name), storagev1alpha1.LabelVolumePool+"="+name
	}
	var found []string
	fences, err := rt.Fences("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	for _, f := range fences.Items {
		if slices.Contains(f.Spec.Enforcers, enforcer) {
			found = append(found, "Fence "+f.Namespace+"/"+f.Name)
			break
		}
	}
	one := metav1.ListOptions{LabelSelector: selector, Limit: 1}
	if kind == runtimeapi.ProviderVolumePool {
		grants, err := rt.VolumeAttachments("").List(ctx, one)
		if err != nil {
			return nil, err
		}
		for _, g := range grants.Items {
			found = append(found, "VolumeAttachment "+g.Namespace+"/"+g.Name)
		}
		return found, nil
	}
	grants, err := rt.NetworkAttachments("").List(ctx, one)
	if err != nil {
		return nil, err
	}
	for _, g := range grants.Items {
		found = append(found, "NetworkAttachment "+g.Namespace+"/"+g.Name)
	}
	return found, nil
}

// VolumeOn names a Volume that the volume scheduler placed on the pool: it labels it first.
func (l providerLookup) VolumeOn(ctx context.Context, pool string) (string, error) {
	volumes, err := l.cs.StorageV1alpha1().Volumes("").List(ctx, metav1.ListOptions{LabelSelector: storagev1alpha1.LabelVolumePool + "=" + pool, Limit: 1})
	if err != nil {
		return "", err
	}
	for _, v := range volumes.Items {
		return "Volume " + v.Namespace + "/" + v.Name, nil
	}
	return "", nil
}
