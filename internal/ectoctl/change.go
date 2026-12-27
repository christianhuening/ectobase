// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package ectoctl

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// The kinds that ectoctl changes, as kubectl names them.
const (
	machine     = "machine"
	computeCell = "computecell"
	host        = "host"
	fence       = "fence"
)

// change is a change of one object. It is sent as one merge patch.
type change struct {
	kind, name string
	// annotations are the ones to set, or to remove with a nil value.
	annotations map[string]*string
	// spec is the merge patch of the spec.
	spec map[string]any
}

// patch is the merge patch. With a resourceVersion it is refused as a conflict if the object
// is no longer the one that was read.
func (c change) patch(resourceVersion string) string {
	meta := map[string]any{}
	if len(c.annotations) > 0 {
		meta["annotations"] = c.annotations
	}
	if resourceVersion != "" {
		meta["resourceVersion"] = resourceVersion
	}
	p := map[string]any{}
	if len(meta) > 0 {
		p["metadata"] = meta
	}
	if len(c.spec) > 0 {
		p["spec"] = c.spec
	}
	b, _ := json.Marshal(p) // of strings and maps: cannot fail
	return string(b)
}

// apply makes the change.
func (t *target) apply(ctx context.Context, c change, resourceVersion string) error {
	data, o := []byte(c.patch(resourceVersion)), metav1.PatchOptions{FieldManager: "ectoctl"}
	var err error
	switch c.kind {
	case machine:
		_, err = t.client.ComputeV1alpha1().Machines(t.ns).Patch(ctx, c.name, types.MergePatchType, data, o)
		err = t.missing(err, "Machine", c.name, atCentral)
	case computeCell:
		_, err = t.client.ComputeV1alpha1().ComputeCells().Patch(ctx, c.name, types.MergePatchType, data, o)
	case host:
		_, err = t.client.RuntimeV1alpha1().Hosts().Patch(ctx, c.name, types.MergePatchType, data, o)
	case fence:
		_, err = t.client.RuntimeV1alpha1().Fences(t.ns).Patch(ctx, c.name, types.MergePatchType, data, o)
	default:
		err = fmt.Errorf("no kind %q", c.kind)
	}
	return err
}

// command is the kubectl command that makes the change.
func (t *target) command(c change) string {
	var args []string
	if len(c.spec) > 0 {
		args = []string{"patch", c.kind, c.name, "--type=merge", "-p", c.patch("")}
	} else {
		args = []string{"annotate", c.kind, c.name, "--overwrite"}
		for _, k := range slices.Sorted(maps.Keys(c.annotations)) {
			if v := c.annotations[k]; v != nil {
				args = append(args, k+"="+*v)
			} else {
				args = append(args, k+"-")
			}
		}
	}
	return t.kubectl(c.kind == machine || c.kind == fence, args...)
}

// kubectl is a kubectl command for the same API server, as a shell takes it.
func (t *target) kubectl(namespaced bool, args ...string) string {
	all := []string{"kubectl"}
	if t.kubeconfig != "" {
		all = append(all, "--kubeconfig", t.kubeconfig)
	}
	if t.context != "" {
		all = append(all, "--context", t.context)
	}
	if namespaced {
		all = append(all, "-n", t.ns)
	}
	all = append(all, args...)
	for i, arg := range all {
		all[i] = quote(arg)
	}
	return strings.Join(all, " ")
}

// hint is the command of ectoctl for the same API server and namespace.
func (t *target) hint(args ...string) string {
	all := []string{"ectoctl"}
	if t.kubeconfig != "" {
		all = append(all, "--kubeconfig", t.kubeconfig)
	}
	if t.context != "" {
		all = append(all, "--context", t.context)
	}
	if t.namespace != "" {
		all = append(all, "-n", t.namespace)
	}
	all = append(all, args...)
	for i, arg := range all {
		all[i] = quote(arg)
	}
	return strings.Join(all, " ")
}

var plain = regexp.MustCompile(`^[A-Za-z0-9_./:=@%+,-]+$`)

// quote writes s as a shell takes it.
func quote(s string) string {
	if plain.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func ptr(s string) *string { return &s }
