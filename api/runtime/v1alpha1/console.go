// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

// The serial console of a VM is a web socket with raw bytes in both directions: the
// subresource machines/console in central, and machineinstances/console, of a run, in a
// cell. It needs the verb create, although a web socket begins with a GET.
const (
	// ConsoleProtocol is the subprotocol of the web socket. A client may leave it out.
	// A message has at most 64 KiB.
	ConsoleProtocol = "v1.console.ectobase.dev"
	// ConsoleCloseCode is the status with which the server closes the web socket. The
	// reason beside it is a ConsoleReason, a colon, a space and a sentence for people,
	// which may be cut.
	ConsoleCloseCode = 4000
	// ConsoleMachineUID is a query parameter of machineinstances/console: the UID of the
	// Machine that the run has to belong to. Central always sends it.
	ConsoleMachineUID = "machineUID"
)

// ConsoleReason says why a console session ended, or why none was opened.
type ConsoleReason string

const (
	// ConsoleTakenOver: another session was opened for the VM.
	ConsoleTakenOver ConsoleReason = "TakenOver"
	// ConsoleMoved: this run of the VM is over. A new session finds the next one, if the
	// VM goes on elsewhere.
	ConsoleMoved ConsoleReason = "Moved"
	// ConsoleDeleted: the VM was deleted.
	ConsoleDeleted ConsoleReason = "Deleted"
	// ConsoleExpired: the session lasted as long as one may. A new one is checked for the
	// right again.
	ConsoleExpired ConsoleReason = "Expired"
	// ConsoleUnreachable: the cell, the host or its machine runtime cannot be reached. That
	// says nothing about the VM.
	ConsoleUnreachable ConsoleReason = "Unreachable"
	// ConsoleUnsupported: the machine runtime has no console, or consoles are not switched
	// on.
	ConsoleUnsupported ConsoleReason = "Unsupported"
	// ConsoleNotRunning: the VM runs nowhere now. No session ends with it: it is only the
	// reason of a refused request.
	ConsoleNotRunning ConsoleReason = "NotRunning"
)
