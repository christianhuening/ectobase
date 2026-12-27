# Copyright ectobase contributors
# SPDX-License-Identifier: Apache-2.0
#
# The kube-apiserver, etcd and kubectl that the tests start (envtest). KUBEBUILDER_ASSETS in the shells
# points here. The hashes are those of envtest-releases.yaml in kubernetes-sigs/controller-tools.
{ pkgs }:
let
  version = "1.33.0";
  sha512 = {
    x86_64-linux = "2cb7f5468ed7cea1492f971b715bcc27069e824cf7d5927b7f127f1e8c75cf086eea050543cdb5f79faee0a2bf775f160adf27443aa7ee845d962d04e9d43ac9";
    aarch64-linux = "366ba32b2154c16e0ce952ed69731feefed187c88030f76a14bda5921a498d0aa25528629fc41c225cf78c91fd4a424a472e38efec91e8fcbd254fac0e150a54";
    x86_64-darwin = "71a387a4cac32b17e22046df594090b6503fc074be8caae78bc80ef83949e292a1290eefe725acd41ce4bec730f7442006f2a9eb19d8e2d4d9df2feb67da04ba";
    aarch64-darwin = "623dc02432905e58738c5611b8b0808437762755003dbaee266ded27dfe9a37d5a75ed6578ac4fbb261c7cd19c0199a7428de77b40b2f881912a4468c4d98d61";
  };
  inherit (pkgs.stdenv.hostPlatform) system go;
in
pkgs.runCommand "envtest-${version}"
{
  src = pkgs.fetchurl {
    url = "https://github.com/kubernetes-sigs/controller-tools/releases/download/envtest-v${version}/envtest-v${version}-${go.GOOS}-${go.GOARCH}.tar.gz";
    sha512 = sha512.${system};
  };
} ''
  mkdir $out
  tar -xzf $src -C $out --strip-components=2
''
