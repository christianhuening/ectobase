// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package cellserver

import (
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/url"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apiserver/pkg/authentication/user"
	"k8s.io/apiserver/pkg/server/dynamiccertificates"

	runtimeapi "github.com/ectobase/ectobase/api/runtime"
	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	"github.com/ectobase/ectobase/internal/cellserver/authn"
	"github.com/ectobase/ectobase/internal/cellserver/boundary"
	"github.com/ectobase/ectobase/internal/cellserver/policy"
	"github.com/ectobase/ectobase/internal/console"
	"github.com/ectobase/ectobase/internal/console/subresource"
)

// consoles opens the console of a run at the computelet of the host that the run is bound to
// (machineinstances/console). It goes by the cell's records, and keeps nothing.
type consoles struct {
	b *boundary.Boundary
	// ca is the cell's own CA, which signed the hosts' certificates, and serving the
	// certificate by which the hosts know this server. Both may change while it runs.
	ca      dynamiccertificates.CAContentProvider
	serving dynamiccertificates.CertKeyContentProvider
}

func (c *consoles) storage() *subresource.Storage {
	return &subresource.Storage{Kind: func() runtime.Object { return &runtimeapi.MachineInstance{} }, Open: c.open}
}

func (c *consoles) open(ctx context.Context, namespace, name string, query url.Values) (*subresource.Session, error) {
	inst, err := c.b.Owner(ctx, namespace, name)
	if err != nil {
		return nil, err
	}
	if inst == nil {
		return nil, apierrors.NewNotFound(runtimev1alpha1.SchemeGroupVersion.WithResource("machineinstances").GroupResource(), name)
	}
	if uid := query.Get(runtimev1alpha1.ConsoleMachineUID); uid != "" && uid != string(inst.Spec.MachineRef.UID) {
		return nil, console.Ended(runtimev1alpha1.ConsoleNotRunning, "%s is a run of another VM of this name", name)
	}
	if end := c.over(ctx, inst, false); end != nil {
		return nil, end
	}
	ref := inst.Spec.HostRef
	if ref == nil {
		return nil, console.Ended(runtimev1alpha1.ConsoleNotRunning, "%s is on no host now%s", name, why(inst))
	}
	host, err := c.b.Host(ctx, ref.Name)
	if err != nil {
		return nil, err
	}
	if host == nil || host.UID != ref.UID {
		return nil, console.Ended(runtimev1alpha1.ConsoleUnreachable, "the host of %s is gone", name)
	}
	if host.Status.ConsoleAddress == "" {
		return nil, console.Ended(runtimev1alpha1.ConsoleUnsupported, "consoles are off in this cell: the host of %s has none", name)
	}
	conn, err := c.dial(ctx, host, inst)
	if err != nil {
		return nil, console.Below("host", err)
	}
	return &subresource.Session{Side: conn, Judge: func(ctx context.Context, end *console.End) *console.End {
		if end != nil && end.Reason != runtimev1alpha1.ConsoleUnreachable {
			return end
		}
		return cmp.Or(c.over(ctx, inst, end != nil), end)
	}}, nil
}

// over says that the run inst, as it was once, is over by the cell's records. A run that is
// being deleted has its console until its host has ended the session (ended). nil: it is not
// over, or the records cannot be read now.
func (c *consoles) over(ctx context.Context, inst *runtimeapi.MachineInstance, ended bool) *console.End {
	moved := console.Ended(runtimev1alpha1.ConsoleMoved, "the run %s is over", inst.Name)
	now, err := c.b.Owner(ctx, inst.Namespace, inst.Name)
	if err != nil {
		return nil
	}
	if now == nil || now.UID != inst.UID || ended && now.DeletionTimestamp != nil {
		return moved
	}
	ref := inst.Spec.AssignmentRef
	if ref == nil {
		return nil
	}
	assignment, err := c.b.Owner(ctx, inst.Namespace, ref.Name)
	if err != nil || assignment == nil || assignment.UID != ref.UID {
		return nil // the run ends with its assignment
	}
	// The record that the cell decides by: a later run has begun, or this one is cut off.
	if e := assignment.Status.Execution; e != nil && (e.Epoch > inst.Spec.Epoch || e.Epoch == inst.Spec.Epoch && e.FenceReason != "") {
		return moved
	}
	return nil
}

// why is what the run says of itself, for a message.
func why(inst *runtimeapi.MachineInstance) string {
	if c := meta.FindStatusCondition(inst.Status.Conditions, runtimev1alpha1.ConditionReady); c != nil && c.Message != "" {
		return ": " + c.Reason + ": " + c.Message
	}
	return ""
}

// dial opens the console of inst at its host.
func (c *consoles) dial(ctx context.Context, host *runtimeapi.Host, inst *runtimeapi.MachineInstance) (*console.Conn, error) {
	pair, err := tls.X509KeyPair(c.serving.CurrentCertKeyContent())
	if err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "https", Host: host.Status.ConsoleAddress, Path: console.Path(inst.Namespace, inst.Name),
		RawQuery: url.Values{console.InstanceUID: {string(inst.UID)}}.Encode()}
	return console.DialTLS(ctx, &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{pair},
		// Not the address counts but the host's name, which isHost checks, with all the rest.
		InsecureSkipVerify: true, VerifyConnection: c.isHost(host.Name)}, u.String())
}

// isHost checks that the other side is the host name of this cell.
func (c *consoles) isHost(name string) func(tls.ConnectionState) error {
	return func(s tls.ConnectionState) error {
		opts, ok := c.ca.VerifyOptions()
		if !ok || len(s.PeerCertificates) == 0 {
			return errors.New("the cell's CA or the host's certificate is missing")
		}
		opts.KeyUsages = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
		opts.Intermediates = x509.NewCertPool()
		for _, i := range s.PeerCertificates[1:] {
			opts.Intermediates.AddCert(i)
		}
		leaf := s.PeerCertificates[0]
		if _, err := leaf.Verify(opts); err != nil {
			return err
		}
		id := &user.DefaultInfo{Name: leaf.Subject.CommonName, Groups: leaf.Subject.Organization}
		if err := policy.ValidateIdentity(id.Name, id.Groups); err != nil {
			return err
		}
		if is, ok := policy.Hypervisor(id); !ok || is != name {
			return fmt.Errorf("the certificate there is of %q (%s), not of the host %s", id.Name, strings.Join(id.Groups, ", "), name)
		}
		if c.b.Revoked(authn.Fingerprint(leaf)) {
			return fmt.Errorf("the certificate of the host %s is retired", name)
		}
		return nil
	}
}
