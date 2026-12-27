// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"os"

	"k8s.io/client-go/rest"

	"github.com/ectobase/ectobase/internal/kubeconfig"
	"github.com/ectobase/ectobase/pkg/sim"
)

const (
	// ownKubeconfig is the value of --kubeconfig without one: what kubectl uses.
	ownKubeconfig = "$KUBECONFIG"
	// contextName is central's context, and begins those of the cells.
	contextName = "ectobase-sim"
)

// addContexts adds the contexts of env to the kubeconfig file, and returns what removes them.
func addContexts(file string, env *sim.Env) (remove func() error, err error) {
	files := []string{file}
	if file == ownKubeconfig {
		if files, err = kubeconfig.Files(); err != nil {
			return nil, err
		}
	}
	context := func(name string, c *rest.Config) kubeconfig.Context {
		return kubeconfig.Context{Name: name, Namespace: "default", Server: c.Host, CA: c.CAData, Certificate: c.CertData, Key: c.KeyData}
	}
	contexts := []kubeconfig.Context{context(contextName, env.Central().Config())}
	names := []string{contextName}
	for _, c := range env.Cells() {
		name := contextName + "-" + c.Name()
		contexts, names = append(contexts, context(name, c.Config())), append(names, name)
	}
	changed, before, err := kubeconfig.Add(files, contexts)
	if err != nil {
		return nil, err
	}
	fmt.Fprintf(os.Stderr, "the contexts %s and %s-CELL are in %s until it ends\n", contextName, contextName, changed)
	return func() error {
		// Those of an environment that was started later are its own.
		if server, err := kubeconfig.Server(files, contextName); err != nil || server != contexts[0].Server {
			return err
		}
		return kubeconfig.Remove(files, names, before)
	}, nil
}
