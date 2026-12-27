// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	"fmt"
	"strconv"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// ConditionLastWritesMissing is True once the Volume may lack writes that a guest was told
// are done: a host did not confirm that all of them arrived, and was cut off. The message
// names the Volume's epoch, the Machine and the host.
//
// It stays, whoever uses the Volume next, until somebody acknowledges it with the
// annotation storage.ectobase.dev/missing-writes-acknowledged.
const (
	ConditionLastWritesMissing = "LastWritesMissing"
	// ReasonNotConfirmed: a host did not confirm that every write arrived.
	ReasonNotConfirmed = "NotConfirmed"
)

// AnnotationMissingWritesAcknowledged, on a Volume, says that somebody knows that writes
// may be missing. Its value is the epoch that the message of LastWritesMissing names. That
// condition then goes, until a later epoch ends in the same way.
const AnnotationMissingWritesAcknowledged = "storage.ectobase.dev/missing-writes-acknowledged"

// missingWritesOf begins the message of ConditionLastWritesMissing.
const missingWritesOf = "epoch %d: "

// LastWritesMissing is the condition of the last writes of epoch, which machine had on host
// ("" if that is not known).
func LastWritesMissing(epoch int64, machine, host string) metav1.Condition {
	who := "the host of Machine " + machine
	if host != "" {
		who = "host " + host + " of Machine " + machine
	}
	return metav1.Condition{Type: ConditionLastWritesMissing, Status: metav1.ConditionTrue, Reason: ReasonNotConfirmed,
		Message: fmt.Sprintf(missingWritesOf+"%s did not confirm that every write arrived, and was cut off. The last writes that its guest was told are done may be missing. "+
			"Check the data, and annotate the Volume %s=%d", epoch, who, AnnotationMissingWritesAcknowledged, epoch)}
}

// MissingWritesEpoch is the epoch that v's ConditionLastWritesMissing is about, 0 without one.
func MissingWritesEpoch(v *Volume) int64 {
	var epoch int64
	if c := meta.FindStatusCondition(v.Status.Conditions, ConditionLastWritesMissing); c != nil {
		_, _ = fmt.Sscanf(c.Message, missingWritesOf, &epoch)
	}
	return epoch
}

// MissingWritesAcknowledged is the epoch of v's AnnotationMissingWritesAcknowledged, 0
// without one, or if it is no number.
func MissingWritesAcknowledged(v *Volume) int64 {
	epoch, _ := strconv.ParseInt(v.Annotations[AnnotationMissingWritesAcknowledged], 10, 64)
	return epoch
}

// TellsMissingWrites reports whether v says that the last writes of epoch may be missing, or
// of a later one, or somebody acknowledged that.
func TellsMissingWrites(v *Volume, epoch int64) bool {
	return max(MissingWritesEpoch(v), MissingWritesAcknowledged(v)) >= epoch
}
