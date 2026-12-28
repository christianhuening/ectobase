// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package testenv

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"slices"
	"time"

	certificatesv1 "k8s.io/api/certificates/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/util/cert"
	"k8s.io/client-go/util/keyutil"
)

// ClientCA is the CA of a kube-apiserver's clients whose key is known, so that
// certificates can be signed for requests. CertFile and KeyFile are what
// kube-controller-manager signs with.
type ClientCA struct {
	CertFile, KeyFile string

	cert *x509.Certificate
	key  *ecdsa.PrivateKey
}

func readClientCA(certFile, keyFile string) *ClientCA {
	return &ClientCA{CertFile: certFile, KeyFile: keyFile, cert: must(cert.CertsFromFile(certFile))[0],
		key: must(keyutil.PrivateKeyFromFile(keyFile)).(*ecdsa.PrivateKey)}
}

// AddUser is base with a certificate of a user in groups.
func (ca *ClientCA) AddUser(base *rest.Config, user string, groups ...string) (*rest.Config, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	cfg := rest.CopyConfig(base)
	cfg.CertData = ca.sign(pkix.Name{CommonName: user, Organization: groups}, &key.PublicKey, 24*time.Hour)
	cfg.KeyData, err = keyutil.MarshalPrivateKeyToPEM(key)
	return cfg, err
}

// sign is a client certificate of subject, valid for life.
func (ca *ClientCA) sign(subject pkix.Name, key any, life time.Duration) []byte {
	now := time.Now()
	return certPEM(must(x509.CreateCertificate(rand.Reader, &x509.Certificate{
		SerialNumber: must(rand.Int(rand.Reader, big.NewInt(1<<62))), Subject: subject, NotBefore: now, NotAfter: now.Add(life),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}, ca.cert, key, ca.key)))
}

func certPEM(der []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: cert.CertificateBlockType, Bytes: der})
}

// SignRequests signs approved requests for client certificates, valid for life, until ctx
// ends: what kube-controller-manager does, which envtest does not have.
func (ca *ClientCA) SignRequests(ctx context.Context, admin kubernetes.Interface, life time.Duration) {
	requests := admin.CertificatesV1().CertificateSigningRequests()
	for ; ctx.Err() == nil; time.Sleep(100 * time.Millisecond) {
		l, err := requests.List(ctx, metav1.ListOptions{})
		if err != nil {
			continue
		}
		for _, r := range l.Items {
			if r.Spec.SignerName != certificatesv1.KubeAPIServerClientSignerName || len(r.Status.Certificate) != 0 ||
				!slices.ContainsFunc(r.Status.Conditions, func(c certificatesv1.CertificateSigningRequestCondition) bool {
					return c.Type == certificatesv1.CertificateApproved
				}) {
				continue
			}
			block, _ := pem.Decode(r.Spec.Request)
			req := must(x509.ParseCertificateRequest(block.Bytes))
			r.Status.Certificate = ca.sign(req.Subject, req.PublicKey, life)
			// A conflict or a central that is away: the next round.
			_, _ = requests.UpdateStatus(ctx, &r, metav1.UpdateOptions{})
		}
	}
}
