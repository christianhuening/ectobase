// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package runtime

import "github.com/ectobase/ectobase/api/internal/delegation"

const (
	// DelegatedEpochs is the length of every range: an assignment at epoch N gives its
	// cell the epochs N+1 to N+1000. Each of its grants gives as many epochs of its own
	// volume or interface.
	DelegatedEpochs    = delegation.Epochs
	DelegatedEpochsLow = delegation.EpochsLow
	// MaxDelegatedMachineEpoch is the highest epoch at which a range of a Machine and its
	// interfaces may end (2^32-1).
	MaxDelegatedMachineEpoch = delegation.MaxMachineEpoch
	MaxDelegatedVolumeEpoch  = delegation.MaxVolumeEpoch
)

// DelegatedRangeEnd is the last epoch of the range that is delegated after base. It is an
// error if that is above limit: the Machine is then not delegated.
func DelegatedRangeEnd(base, limit int64) (int64, error) { return delegation.RangeEnd(base, limit) }
