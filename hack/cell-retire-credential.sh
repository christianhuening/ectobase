#!/usr/bin/env bash
# Copyright ectobase contributors
# SPDX-License-Identifier: Apache-2.0
#
# hack/cell-retire-credential.sh CERT REASON: retires a host's or a provider's
# certificate in a cell (cell allocation and fencing design §4.20, T3), and
# returns once the retirement is complete:
#
#   1. creates the RevokedHostCredential named after CERT's fingerprint
#      ("sha256-" and the hex SHA-256 of its DER encoding), for the host or
#      the provider its CN names (system:hypervisor:<host>, system:provider:<name>),
#      with CERT's expiry as spec.notAfter;
#   2. reads its resourceVersion R;
#   3. finds the cell-apiserver's pods in the Kubernetes that they run in, and asks each,
#      through a forwarded port, for /readyz/fence?revision=R until it answers OK: the replica
#      has applied the retirement, ended the host's open watches, and refuses CERT. A provider's
#      open watches go on until their connection ends.
#
# Only then may the Host be replaced or the machine decommissioned
# (docs/operate/hosts.md, "Host incarnations and retiring a host's credential"). A
# provider's certificate is good in every cell, so run it once in each. Run it as a cell
# admin: KUBECONFIG names the cell-apiserver and an admin's credentials.
#
# Environment:
#   HOSTING_KUBECONFIG      kubeconfig of the Kubernetes that the cell's pods run in, for step 3.
#                           The cell's own API does not know its pods. Without it the certificate is
#                           retired, but the script cannot say when that is complete, and fails.
#   HOSTING_CONTEXT         its context (default the current one)
#   CELL_APISERVER_NAMESPACE  the namespace of the cell-apiserver there (default ectobase-system)
#   CELL_APISERVER_TLS_NAME the name its serving certificate carries (default that of the Service
#                           ectobase-apiserver in that namespace)
#   TIMEOUT                 seconds to wait for completion (default 300)
set -euo pipefail

if [ $# -ne 2 ]; then
	echo "usage: $0 CERT REASON" >&2
	exit 2
fi
cert=$1
reason=$2
ns=${CELL_APISERVER_NAMESPACE:-ectobase-system}
tls_name=${CELL_APISERVER_TLS_NAME:-ectobase-apiserver.$ns.svc}
timeout=${TIMEOUT:-300}

fingerprint="sha256-$(openssl x509 -in "$cert" -outform der | sha256sum | cut -d' ' -f1)"
cn=$(openssl x509 -in "$cert" -noout -subject -nameopt multiline | sed -n 's/^ *commonName *= *//p')
case $cn in
system:hypervisor:?*) field=host name_of=${cn#system:hypervisor:} ;;
system:provider:?*) field=provider name_of=${cn#system:provider:} ;;
*)
	echo "$cert is of no host and no provider (CN $cn)" >&2
	exit 1
	;;
esac
not_after=$(date -u -d "$(openssl x509 -in "$cert" -noout -enddate | cut -d= -f2)" +%Y-%m-%dT%H:%M:%SZ)
now=$(date -u +%Y-%m-%dT%H:%M:%SZ)

# A second run only waits: the record stays as the first one made it.
if kubectl get revokedhostcredential "$fingerprint" >/dev/null 2>&1; then
	echo ">> $fingerprint of the $field $name_of is retired already"
else
	echo ">> retiring $fingerprint of the $field $name_of (expires $not_after)"
	kubectl apply --server-side --field-manager=cell-retire-credential -f - <<EOF
apiVersion: runtime.ectobase.dev/v1alpha1
kind: RevokedHostCredential
metadata:
  name: $fingerprint
spec:
  $field: "$name_of"
  revokedAt: "$now"
  reason: "$reason"
  notAfter: "$not_after"
EOF
fi
rev=$(kubectl get revokedhostcredential "$fingerprint" -o jsonpath='{.metadata.resourceVersion}')
if [ -z "${HOSTING_KUBECONFIG:-}" ]; then
	echo "retired at revision $rev, but whether each replica has applied it is not known: set HOSTING_KUBECONFIG, and run this again. Do not replace a Host yet" >&2
	exit 1
fi
# An array and no function: the shell would run that in a process of its own, and kill would miss kubectl.
hosting=(kubectl --kubeconfig "$HOSTING_KUBECONFIG" ${HOSTING_CONTEXT:+--context "$HOSTING_CONTEXT"} -n "$ns")

out=$(mktemp)
forward=
trap '[ -z "$forward" ] || kill "$forward" 2>/dev/null || true; rm -f "$out"' EXIT

# applied POD: whether that replica has applied the retirement.
applied() {
	local port="" ok=1
	: >"$out"
	"${hosting[@]}" port-forward "pod/$1" :https >"$out" 2>&1 &
	forward=$!
	for _ in $(seq 50); do
		port=$(sed -n 's/^Forwarding from 127\.0\.0\.1:\([0-9]*\) .*/\1/p' "$out")
		if [ -n "$port" ] || ! kill -0 "$forward" 2>/dev/null; then break; fi
		sleep 0.1
	done
	if [ -n "$port" ] && kubectl --server "https://127.0.0.1:$port" --tls-server-name "$tls_name" --request-timeout 10s \
		get --raw "/readyz/fence?revision=$rev" >/dev/null 2>&1; then
		ok=0
	fi
	kill "$forward" 2>/dev/null || true
	wait "$forward" 2>/dev/null || true
	forward=
	return "$ok"
}

echo ">> waiting for every cell-apiserver to apply revision $rev"
deadline=$((SECONDS + timeout))
while :; do
	# Every pod that has not ended, ready or not: one that is not ready now may answer later.
	pods=$("${hosting[@]}" get pods -l app.kubernetes.io/component=apiserver -o json |
		jq -r '.items[] | select(.status.phase != "Succeeded" and .status.phase != "Failed") | .metadata.name')
	pending=0
	if [ -z "$pods" ]; then
		pending=1
		echo "   no cell-apiserver found in the namespace $ns"
	fi
	for pod in $pods; do
		if ! applied "$pod"; then
			pending=1
			echo "   $pod has not applied it yet"
		fi
	done
	if [ "$pending" -eq 0 ]; then
		echo ">> complete: every cell-apiserver refuses $fingerprint"
		exit 0
	fi
	if [ "$SECONDS" -ge "$deadline" ]; then
		echo "the retirement is not complete after ${timeout}s: the certificate may still be admitted. Do not replace a Host yet" >&2
		exit 1
	fi
	sleep 2
done
