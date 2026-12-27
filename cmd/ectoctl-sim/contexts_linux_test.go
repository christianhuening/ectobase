// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/ectobase/ectobase/client-go/clientset/versioned"
)

// TestKubeconfig: the contexts work while the environment runs, and after it the kubeconfig is
// what it was.
func TestKubeconfig(t *testing.T) {
	tmp, was := temporary(t), []byte("apiVersion: v1\nkind: Config\nclusters: []\nusers: []\ncontexts:\n- name: work # mine\n  context:\n    cluster: work\n    user: me\ncurrent-context: work\n")
	file := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(file, was, 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := startUp(t, tmp, filepath.Join(tmp, "env"), "--kubeconfig="+file)
	for _, name := range []string{"", contextName + "-cell-1"} {
		config, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(&clientcmd.ClientConfigLoadingRules{ExplicitPath: file},
			&clientcmd.ConfigOverrides{CurrentContext: name}).ClientConfig()
		if err != nil {
			t.Fatal(err)
		}
		c, err := versioned.NewForConfig(config)
		if err != nil {
			t.Fatal(err)
		}
		if name == "" {
			_, err = c.ComputeV1alpha1().ComputeCells().List(t.Context(), metav1.ListOptions{})
		} else {
			_, err = c.RuntimeV1alpha1().Hosts().List(t.Context(), metav1.ListOptions{})
		}
		if err != nil {
			t.Errorf("context %q: %v", name, err)
		}
	}
	if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	if code := exitCode(t, cmd.Wait()); code != 0 {
		t.Errorf("it returned %d", code)
	}
	if now, err := os.ReadFile(file); err != nil || !bytes.Equal(now, was) {
		t.Errorf("%v, and the kubeconfig is\n%s", err, now)
	}
}
