// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// +genclient
// +genclient:nonNamespaced
// +genclient:noStatus
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// RevokedHostCredential shuts out one certificate of a host or of a provider in this cell.
// From its creation on the API server of the cell refuses that certificate. A certificate
// that the host or provider gets later is not affected.
//
// The name is "sha256-" and the SHA-256 of the certificate (DER) in lower-case hex. Only a
// cell has it, and only an administrator of the cell writes it.
//
// It ends the open watches of a host at once. Those of a provider go on until their
// connection ends.
type RevokedHostCredential struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec RevokedHostCredentialSpec `json:"spec"`
}

// RevokedHostCredentialSpec says which certificate it is. It never changes. Either host or
// provider is set.
type RevokedHostCredentialSpec struct {
	// Host is the host that the certificate is for. The CN of the certificate is
	// system:hypervisor:<host>.
	// +optional
	Host string `json:"host,omitempty"`
	// Provider is the provider that the certificate is for: volumepool/<pool>, or the name
	// of the network plugin. The CN of the certificate is system:provider:<provider>.
	// +optional
	Provider string `json:"provider,omitempty"`
	// RevokedAt is when it was shut out.
	RevokedAt metav1.Time `json:"revokedAt"`
	// Reason that the administrator gave.
	// +optional
	Reason string `json:"reason,omitempty"`
	// NotAfter is when the certificate expires. After that the object can be deleted.
	NotAfter metav1.Time `json:"notAfter"`
}

// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// RevokedHostCredentialList is a list of RevokedHostCredential objects.
type RevokedHostCredentialList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`

	Items []RevokedHostCredential `json:"items"`
}
