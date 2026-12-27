// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package console

// The computelet serves the consoles of its host's VMs to the cell-apiserver, at
// /console/NAMESPACE/NAME of a MachineInstance.

// ServerName is the CN of the cell-apiserver's certificate, which has no group. With it the
// cell-apiserver opens consoles at its hosts, which take them from nobody else. It is no
// identity at the cell's own API.
const ServerName = "ectobase-cell-apiserver"

// InstanceUID is the query parameter of a computelet's console with the UID of the instance.
const InstanceUID = "uid"

// Path is where a computelet has the console of the instance name.
func Path(namespace, name string) string { return "/console/" + namespace + "/" + name }
