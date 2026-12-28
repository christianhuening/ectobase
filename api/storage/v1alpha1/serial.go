// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import "k8s.io/apimachinery/pkg/types"

// serialLen is the longest serial number that a virtio disk can have.
const serialLen = 20

// Serial is the serial number of the disk that a guest has of the Volume with uid: the
// beginning of the UID, so the same on every host and in every cell.
func Serial(uid types.UID) string { return string(uid[:min(len(uid), serialLen)]) }
