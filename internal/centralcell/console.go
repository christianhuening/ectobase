// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package centralcell

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/spf13/pflag"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apiserver/pkg/authorization/authorizer"
	genericapiserver "k8s.io/apiserver/pkg/server"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	"github.com/ectobase/ectobase/api/compute"
	computev1alpha1 "github.com/ectobase/ectobase/api/compute/v1alpha1"
	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	"github.com/ectobase/ectobase/client-go/clientset/versioned"
	"github.com/ectobase/ectobase/internal/console"
	"github.com/ectobase/ectobase/internal/console/subresource"
)

// consoles opens the console of a Machine at the API server of the cell that has it
// (machines/console). It is the one thing for which central calls a cell. It goes by the
// Machine's status, which the cell reported, and keeps nothing.
type consoles struct {
	// secret is NAMESPACE/NAME of the Secret with central's certificate for it. Empty:
	// central has no consoles.
	secret string

	central versioned.Interface
	kube    kubernetes.Interface
}

func (c *consoles) storage() *subresource.Storage {
	return &subresource.Storage{Kind: func() runtime.Object { return &compute.Machine{} }, Open: c.open}
}

func (c *consoles) addFlags(fs *pflag.FlagSet) {
	fs.StringVar(&c.secret, "console-client-secret", "", "NAMESPACE/NAME of the Secret (tls.crt, tls.key) with which central opens the consoles of VMs at their cells. It is read for each session. Empty: central has no consoles.")
}

// connect makes the clients. Central's own reads are not held up by a client's limit: a full
// server looks for 500 sessions every few seconds.
func (c *consoles) connect(conf *genericapiserver.RecommendedConfig) (err error) {
	if c.secret == "" {
		return nil
	}
	if ns, name, ok := strings.Cut(c.secret, "/"); !ok || ns == "" || name == "" || strings.Contains(name, "/") {
		return fmt.Errorf("--console-client-secret %q must be NAMESPACE/NAME", c.secret)
	}
	own := rest.CopyConfig(conf.LoopbackClientConfig)
	own.QPS = -1
	if c.central, err = versioned.NewForConfig(own); err != nil {
		return err
	}
	if conf.ClientConfig == nil {
		return errors.New("--console-client-secret needs the Kubernetes that central runs in")
	}
	c.kube, err = kubernetes.NewForConfig(conf.ClientConfig)
	return err
}

func (c *consoles) open(ctx context.Context, namespace, name string, _ url.Values) (*subresource.Session, error) {
	if c.secret == "" {
		return nil, console.Ended(runtimev1alpha1.ConsoleUnsupported, "consoles are off in central")
	}
	m, err := c.central.ComputeV1alpha1().Machines(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	if !runs(m) {
		return nil, console.Ended(runtimev1alpha1.ConsoleNotRunning, "%s runs nowhere now%s", name, whyNot(m))
	}
	cell, err := c.central.ComputeV1alpha1().ComputeCells().Get(ctx, m.Status.Responsible.Name, metav1.GetOptions{})
	switch {
	case apierrors.IsNotFound(err):
		return nil, console.Ended(runtimev1alpha1.ConsoleUnreachable, "the cell of %s is gone", name)
	case err != nil:
		return nil, err
	case cell.Spec.Revoked || cell.Status.Endpoint == nil:
		return nil, console.Ended(runtimev1alpha1.ConsoleUnreachable, "central has no connection to the cell of %s", name)
	}
	conn, err := c.dial(ctx, cell.Status.Endpoint, m)
	if err != nil {
		return nil, err
	}
	return &subresource.Session{Side: conn, Judge: func(ctx context.Context, end *console.End) *console.End { return c.judge(ctx, m, end) }}, nil
}

// certificate reads central's certificate and key, and checks that they are good now: a cell
// would only end the connection.
func (c *consoles) certificate(ctx context.Context) (crt, key []byte, err error) {
	ns, name, _ := strings.Cut(c.secret, "/")
	s, err := c.kube.CoreV1().Secrets(ns).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, nil, err
	}
	crt, key = s.Data[corev1.TLSCertKey], s.Data[corev1.TLSPrivateKeyKey]
	pair, err := tls.X509KeyPair(crt, key)
	if err != nil {
		return nil, nil, fmt.Errorf("the Secret %s: %w", c.secret, err)
	}
	if now := time.Now(); now.Before(pair.Leaf.NotBefore) || now.After(pair.Leaf.NotAfter) {
		return nil, nil, fmt.Errorf("the certificate in the Secret %s is valid from %s to %s", c.secret, pair.Leaf.NotBefore, pair.Leaf.NotAfter)
	}
	return crt, key, nil
}

// dial opens the console of m's run at its cell.
func (c *consoles) dial(ctx context.Context, cell *computev1alpha1.CellEndpoint, m *computev1alpha1.Machine) (*console.Conn, error) {
	crt, key, err := c.certificate(ctx)
	if err != nil {
		return nil, &console.End{Reason: runtimev1alpha1.ConsoleUnreachable, Message: "central's own certificate for the consoles of its cells is not valid. The log of central's API server says why", Cause: err}
	}
	cfg := &rest.Config{Host: cell.Server, TLSClientConfig: rest.TLSClientConfig{CAData: cell.CABundle, CertData: crt, KeyData: key}}
	u, err := url.Parse(cell.Server)
	if err != nil {
		return nil, console.Below("cell", err)
	}
	u = u.JoinPath("apis", runtimev1alpha1.SchemeGroupVersion.Group, runtimev1alpha1.SchemeGroupVersion.Version,
		"namespaces", m.Namespace, "machineinstances", fmt.Sprintf("%s.e%d", m.Name, m.Status.ExecutionEpoch), subresource.Name)
	u.RawQuery = url.Values{runtimev1alpha1.ConsoleMachineUID: {string(m.UID)}}.Encode()
	conn, err := console.Dial(ctx, cfg, u.String())
	if apierrors.IsNotFound(err) {
		return nil, &console.End{Reason: runtimev1alpha1.ConsoleNotRunning, Message: "the cell does not have this run of " + m.Name + " now", Cause: err}
	}
	if err != nil {
		return nil, console.Below("cell", err)
	}
	return conn, nil
}

// judge says how the session of m, as it was once, ended (end), or whether it is over (nil).
func (c *consoles) judge(ctx context.Context, m *computev1alpha1.Machine, end *console.End) *console.End {
	if end != nil && !slices.Contains([]runtimev1alpha1.ConsoleReason{runtimev1alpha1.ConsoleUnreachable, runtimev1alpha1.ConsoleMoved, runtimev1alpha1.ConsoleNotRunning}, end.Reason) {
		return end
	}
	now, err := c.central.ComputeV1alpha1().Machines(m.Namespace).Get(ctx, m.Name, metav1.GetOptions{})
	switch {
	case apierrors.IsNotFound(err) || err == nil && (now.UID != m.UID || end != nil && now.DeletionTimestamp != nil):
		return console.Ended(runtimev1alpha1.ConsoleDeleted, "%s is deleted", m.Name)
	case err == nil && (!runs(now) || now.Status.ExecutionEpoch != m.Status.ExecutionEpoch || now.Status.Responsible.Name != m.Status.Responsible.Name):
		return console.Ended(runtimev1alpha1.ConsoleMoved, "this run of %s is over", m.Name)
	}
	return end
}

// runs reports whether a cell has m and runs it.
func runs(m *computev1alpha1.Machine) bool {
	r := m.Status.Responsible
	return m.Status.ExecutionEpoch > 0 && r != nil && r.Name != "" && r.Name != "central"
}

// whyNot is what m's conditions say to that, for a message.
func whyNot(m *computev1alpha1.Machine) string {
	for _, t := range []string{computev1alpha1.ConditionVolumesReady, computev1alpha1.ConditionNetworkReady, computev1alpha1.ConditionHostScheduled, computev1alpha1.ConditionInstanceReady} {
		for _, c := range m.Status.Conditions {
			if c.Type == t && c.Status != metav1.ConditionTrue {
				return ": " + c.Reason + ": " + c.Message
			}
		}
	}
	return ""
}

// consoleRights lets a user open a console only with the verb create on it, beside the get that
// a web socket is: a role with get on everything opens none.
type consoleRights struct{ authorizer.Authorizer }

func (r consoleRights) Authorize(ctx context.Context, a authorizer.Attributes) (authorizer.Decision, string, error) {
	d, reason, err := r.Authorizer.Authorize(ctx, a)
	if d != authorizer.DecisionAllow || !subresource.IsRequest(a) {
		return d, reason, err
	}
	return r.Authorizer.Authorize(ctx, subresource.AsCreate(a))
}
