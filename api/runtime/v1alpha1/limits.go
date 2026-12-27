// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import runtimeapi "github.com/ectobase/ectobase/api/runtime"

// How much a cell can report to central at most: 16 storage addresses of a host, 512 bytes
// for the endpoint of a live migration, 1024 bytes for a message.
const (
	MaxHostAddresses         = runtimeapi.MaxHostAddresses
	MaxEndpointLength        = runtimeapi.MaxEndpointLength
	MaxReportedMessageLength = runtimeapi.MaxReportedMessageLength
	MaxReportedReasonLength  = runtimeapi.MaxReportedReasonLength
)
