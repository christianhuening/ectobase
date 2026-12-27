# The reference pages (cmd/docgen) as the code makes them, offline, and the check
# that docs/reference has them. ectobase is the package of nix/packages.nix.
{ lib, runCommand, buf, ectobase }:
let
  root = ../..;
  # Without what no program is made of, so that a change of the documentation or of
  # CI builds none of them again.
  programs = ectobase.overrideAttrs {
    pname = "ectobase-docgen";
    version = "0";
    src = lib.fileset.toSource {
      inherit root;
      fileset = lib.fileset.difference root (lib.fileset.unions (map lib.fileset.maybeMissing
        [ ../../.github ../../docs ../../models ../../nix ../../flake.nix ../../flake.lock ../../Makefile ../../zensical.toml ]));
    };
    subPackages = map (d: "cmd/${d}") (lib.attrNames (builtins.readDir ../../cmd));
  };
  sources = lib.fileset.toSource {
    inherit root;
    fileset = lib.fileset.unions [ ../../api ../../buf.yaml ../../cmd ../../deploy/helm ../../eri ];
  };
in
rec {
  reference = runCommand "ectobase-docs-reference" { nativeBuildInputs = [ buf programs ]; } ''
    export HOME=$TMPDIR
    cd ${sources}
    buf build --as-file-descriptor-set -o $TMPDIR/eri.binpb
    mkdir $out
    docgen -bin ${programs}/bin -descriptors $TMPDIR/eri.binpb -out $out
  '';

  # The other pages below docs/reference are written by hand.
  check = runCommand "ectobase-docs-reference-check" { } ''
    for page in $(cd ${reference} && ls); do
      diff -ru ${../../docs/reference}/$page ${reference}/$page || stale=1
    done
    if [ -n "''${stale-}" ]; then
      echo "docs/reference is not current: run make docs-reference and commit its changes" >&2
      exit 1
    fi
    touch $out
  '';
}
