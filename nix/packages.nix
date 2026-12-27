# The binaries and their images (dockerTools). rev tags the images.
{ pkgs, rev, simKubernetes }:
let
  lib = pkgs.lib;
  binaries = [
    "ectobase-apiserver"
    "ectobase-controller-manager"
    "ectobase-cell-agent"
    "ectobase-cell-scheduler"
    "ectobase-cell-controller-manager"
    "ectobase-computelet"
  ] ++ withoutImage;
  # ectobase-volumeprovider is for storage providers that are not in Go, and no test runs it
  # against a backend yet. ectobase-networkprovider is for tests (docs/providers/index.md).
  # Whoever needs one builds it from source.
  withoutImage = [
    "ectobase-volumeprovider"
    "ectobase-networkprovider"
  ];
  # Components that run as root: the computelet dials the providers' sockets,
  # which are root's (mode 0600).
  root = [ "ectobase-computelet" ];
  ectobase = pkgs.buildGoModule {
    pname = "ectobase";
    version = rev;
    src = lib.cleanSource ../.;
    vendorHash = lib.fileContents ./vendor-hash;
    # One name at every revision: the modules are fetched again only when
    # go.mod or go.sum change. go mod vendor copies eri/ (replace => ./eri)
    # into the vendor directory, whose fixed name and hash would then build
    # a stale eri/ forever: it is removed there, and preBuild copies the
    # source's eri/ in (hack/test-nix-eri.sh checks it). The vendor
    # directory's preBuild is not the build's. Importing a new eri package
    # still changes vendor/modules.txt: run make vendor-hash then.
    overrideModAttrs = _: {
      name = "ectobase-go-modules";
      preBuild = "";
      postInstall = ''
        rm -r $out/github.com/ectobase/ectobase/eri
        rmdir --ignore-fail-on-non-empty $out/github.com/ectobase/ectobase $out/github.com/ectobase
      '';
    };
    preBuild = ''
      chmod -R u+w vendor
      mkdir -p vendor/github.com/ectobase/ectobase
      cp -r eri vendor/github.com/ectobase/ectobase/eri
    '';
    subPackages = map (b: "cmd/${b}") binaries;
    env.CGO_ENABLED = "0";
    ldflags = [ "-s" "-w" ];
    # make test runs the tests (envtest); the sandbox has no apiserver.
    doCheck = false;
  };
  # The registry shows these, and links the image to its repository.
  labels = {
    "org.opencontainers.image.source" = "https://github.com/ectobase/ectobase";
    "org.opencontainers.image.licenses" = "Apache-2.0";
    "org.opencontainers.image.revision" = rev;
  };
  # One binary per package, so that an image holds only its own.
  bin = name: pkgs.runCommand name { meta.mainProgram = name; } ''
    install -Dm755 ${ectobase}/bin/${name} $out/bin/${name}
  '';
  image = name: pkgs.dockerTools.buildLayeredImage {
    name = "ghcr.io/ectobase/${name}";
    tag = rev;
    contents = [ pkgs.cacert ];
    config = {
      Entrypoint = [ "${bin name}/bin/${name}" ];
      User = if builtins.elem name root then "0:0" else "65532:65532";
      Env = [ "SSL_CERT_FILE=/etc/ssl/certs/ca-bundle.crt" ];
      Labels = labels;
    };
  };
in
lib.genAttrs binaries bin
// lib.listToAttrs (map (b: lib.nameValuePair "image-${b}" (image b)) (lib.subtractLists withoutImage binaries))
// {
  inherit ectobase;
  # The command line program (docs/get-started/ectoctl.md). It has no image.
  ectoctl = ectobase.overrideAttrs (old: {
    pname = "ectoctl";
    subPackages = [ "cmd/ectoctl" ];
    nativeBuildInputs = old.nativeBuildInputs ++ [ pkgs.installShellFiles ];
    postInstall = ''
      for shell in bash zsh fish; do
        $out/bin/ectoctl completion $shell > ectoctl.$shell
      done
      installShellCompletion ectoctl.{bash,zsh,fish}
    '';
    meta.mainProgram = "ectoctl";
  });
  # The simulator, for providers that are not in Go (docs/providers/simulator.md).
  ectoctl-sim = ectobase.overrideAttrs (old: {
    pname = "ectoctl-sim";
    subPackages = [ "cmd/ectoctl-sim" ];
    nativeBuildInputs = old.nativeBuildInputs ++ [ pkgs.makeWrapper ];
    postInstall = ''
      wrapProgram $out/bin/ectoctl-sim --set-default ECTOBASE_SIM_KUBERNETES_BINARIES ${simKubernetes}
    '';
    meta.mainProgram = "ectoctl-sim";
  });
}
