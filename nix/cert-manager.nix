# Copyright ectobase contributors
# SPDX-License-Identifier: Apache-2.0
#
# The cert-manager of the tests, of core's (hack/cert-manager-smoke.sh) and of ectobase-e2e: its
# upstream manifest and images, pinned by cert-manager.json. Renovate moves the version there, and
# hack/update-cert-manager.sh sets the hashes. The images have to be loaded into the cluster, as the
# manifest never pulls them. The one that solves ACME challenges is left out: no Issuer uses ACME.
{ pkgs }:
let
  pin = builtins.fromJSON (builtins.readFile ./cert-manager.json);
  inherit (pin) version;
in
{
  manifest = pkgs.runCommand "cert-manager-${version}.yaml"
    {
      src = pkgs.fetchurl {
        url = "https://github.com/cert-manager/cert-manager/releases/download/${version}/cert-manager.yaml";
        hash = pin.manifest;
      };
    } ''
    substitute $src $out --replace-fail 'imagePullPolicy: IfNotPresent' 'imagePullPolicy: Never'
  '';

  images = builtins.mapAttrs
    (name: image:
      let imageName = "quay.io/jetstack/cert-manager-${name}"; in
      pkgs.dockerTools.pullImage {
        inherit imageName;
        inherit (image) imageDigest hash;
        finalImageName = imageName;
        finalImageTag = version;
      })
    pin.images;
}
