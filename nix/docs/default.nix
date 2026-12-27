# The documentation site, built with Zensical from zensical.toml and docs/.
{ pkgs, docsLib }:
let
  inherit (pkgs) lib;
in
docsLib.mkSite {
  inherit pkgs;
  name = "ectobase-docs";
  src = lib.fileset.toSource {
    root = ../../.;
    fileset = lib.fileset.unions [
      ../../zensical.toml
      ../../docs
    ];
  };
}
