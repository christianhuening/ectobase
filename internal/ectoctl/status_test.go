// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package ectoctl_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	computev1alpha1 "github.com/ectobase/ectobase/api/compute/v1alpha1"
	"github.com/ectobase/ectobase/internal/ectoctl"
)

type drainReport struct {
	WaitsFor, Notes []struct{ Condition, Reason, Do string }
}

// Hold the Machine still between a spec change and the next status
// write so both output formats read the same observation.
func drainStatus(t *testing.T, m *computev1alpha1.Machine) (string, drainReport) {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/apis/compute.ectobase.dev/v1alpha1/namespaces/shop/machines/web":
			_ = json.NewEncoder(w).Encode(m)
		case "/apis/storage.ectobase.dev/v1alpha1/namespaces/shop/volumes/boot":
			_, _ = w.Write([]byte(`{"apiVersion":"storage.ectobase.dev/v1alpha1","kind":"Volume","metadata":{"name":"boot","namespace":"shop"},"spec":{"size":"1Gi"},"status":{"phase":"Available"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer s.Close()
	config := filepath.Join(t.TempDir(), "kubeconfig")
	if err := os.WriteFile(config, []byte(`{"clusters":[{"name":"c","cluster":{"server":"`+s.URL+`"}}],"contexts":[{"name":"c","context":{"cluster":"c","namespace":"shop"}}],"current-context":"c"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(extra ...string) string {
		var out, errs bytes.Buffer
		args := append([]string{"--kubeconfig", config, "status", "web"}, extra...)
		if code := ectoctl.Main(t.Context(), ectoctl.IO{In: strings.NewReader(""), Out: &out, Err: &errs}, args); code != 0 {
			t.Fatalf("status returned %d: %s", code, errs.String())
		}
		return out.String()
	}
	text, raw := run(), run("-o", "json")
	var report drainReport
	if err := json.Unmarshal([]byte(raw), &report); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(text+raw, "delete it") {
		t.Errorf("a reported drain alone must not advise deletion:\n%s\n%s", text, raw)
	}
	return text, report
}

func drainingMachine() *computev1alpha1.Machine {
	m := &computev1alpha1.Machine{
		TypeMeta:   metav1.TypeMeta{Kind: "Machine", APIVersion: "compute.ectobase.dev/v1alpha1"},
		ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "shop", UID: "one", Generation: 4},
		Spec: computev1alpha1.MachineSpec{
			MachineClassRef:  computev1alpha1.LocalObjectReference{Name: "small"},
			Volumes:          []computev1alpha1.MachineVolume{{Name: "root", VolumeRef: computev1alpha1.LocalObjectReference{Name: "boot"}}},
			EvictionStrategy: computev1alpha1.EvictionStrategyExternal,
		},
	}
	m.Status.Conditions = []metav1.Condition{{
		Type: "EvictionRequested", Status: metav1.ConditionTrue, Reason: "HostDrain", ObservedGeneration: 4,
		Message: "its host waits for the controller of the Machine to replace and delete it",
	}}
	return m
}

func TestDrainAdvice(t *testing.T) {
	for _, reason := range []string{"HostDrain", "CellDrain"} {
		t.Run(reason, func(t *testing.T) {
			m := drainingMachine()
			m.Status.Conditions[0].Reason = reason
			text, report := drainStatus(t, m)
			if len(report.Notes) != 0 || len(report.WaitsFor) != 1 || report.WaitsFor[0].Reason != reason ||
				!strings.Contains(report.WaitsFor[0].Do, "check the drain") {
				t.Errorf("expected a current request: %+v", report)
			}
			if !strings.Contains(text, "EvictionRequested=True/"+reason) || !strings.Contains(text, "check the drain") {
				t.Errorf("expected guidance to confirm the drain: %s", text)
			}
		})
	}
	for _, status := range []metav1.ConditionStatus{metav1.ConditionFalse, metav1.ConditionUnknown} {
		t.Run(string(status), func(t *testing.T) {
			m := drainingMachine()
			m.Status.Conditions[0].Status = status
			text, report := drainStatus(t, m)
			if strings.Contains(text, "EvictionRequested") || len(report.WaitsFor)+len(report.Notes) != 0 {
				t.Error("only a true condition reports an eviction request")
			}
		})
	}
	for _, tc := range []struct {
		name   string
		change func(*computev1alpha1.Machine)
	}{
		{"re-enabled", func(m *computev1alpha1.Machine) { m.Status.Conditions[0].ObservedGeneration = 2 }},
		{"withdrawn", func(m *computev1alpha1.Machine) { m.Spec.EvictionStrategy = "" }},
		{"unknown generation", func(m *computev1alpha1.Machine) { m.Generation, m.Status.Conditions[0].ObservedGeneration = 0, 0 }},
		{"deleting", func(m *computev1alpha1.Machine) { now := metav1.Now(); m.DeletionTimestamp = &now }},
		{"unknown reason", func(m *computev1alpha1.Machine) { m.Status.Conditions[0].Reason = "Other" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := drainingMachine()
			tc.change(m)
			reason := m.Status.Conditions[0].Reason
			text, report := drainStatus(t, m)
			if report.WaitsFor == nil || len(report.WaitsFor) != 0 || len(report.Notes) != 1 ||
				report.Notes[0].Condition != "EvictionRequested" || report.Notes[0].Reason != reason || report.Notes[0].Do != "" {
				t.Errorf("expected a note about the unconfirmed request: %+v", report)
			}
			if !strings.Contains(text, "EvictionRequested=True/"+reason) || !strings.Contains(text, "Also:") || !strings.Contains(text, "unconfirmed") {
				t.Errorf("expected the request without deletion advice: %s", text)
			}
		})
	}
}
