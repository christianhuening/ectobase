#!/usr/bin/env bash
# Copyright ectobase contributors
# SPDX-License-Identifier: Apache-2.0
#
# hack/update-cert-manager.sh: sets the hashes in nix/cert-manager.json to those of the version
# there. The file stays as it is if anything fails.
set -euo pipefail

if ! command -v nix-prefetch-docker >/dev/null || ! command -v jq >/dev/null; then
  exec nix shell --inputs-from . nixpkgs#nix-prefetch-docker nixpkgs#jq --command "$0" "$@"
fi

file=nix/cert-manager.json
pin=$(cat "$file")
version=$(jq -er .version <<<"$pin")
url=https://github.com/cert-manager/cert-manager/releases/download/$version/cert-manager.yaml
hash=$(nix store prefetch-file --json "$url" | jq -er .hash)
pin=$(jq --arg hash "$hash" '.manifest = $hash' <<<"$pin")
for name in $(jq -r '.images | keys_unsorted[]' <<<"$pin"); do
  image=quay.io/jetstack/cert-manager-$name
  got=$(nix-prefetch-docker --json --quiet --os linux --arch amd64 \
    --image-name "$image" --image-tag "$version" --final-image-name "$image" --final-image-tag "$version")
  pin=$(jq --arg name "$name" --argjson got "$got" '.images[$name] = ($got | {imageDigest, hash})' <<<"$pin")
done
echo "$pin" >"$file"
echo "$file: cert-manager $version"
