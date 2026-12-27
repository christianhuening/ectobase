{
  description = "ectobase core development environment";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
    flake-utils.url = "github:numtide/flake-utils";
  };

  outputs = { self, nixpkgs, flake-utils, ... }:
    {
      # The theme and the build of the documentation sites, for the providers' repositories.
      lib.docs = import ./lib/docs.nix;
    } // flake-utils.lib.eachDefaultSystem (system:
      let
        pkgs = import nixpkgs { inherit system; };
        lib = pkgs.lib;
        k8sSchemas = pkgs.callPackage ./nix/k8s-schemas.nix { };
        # What the simulator (cmd/ectobase-sim) runs of Kubernetes, without the
        # rest of it.
        simKubernetes = pkgs.runCommand "ectobase-sim-kubernetes" { } ''
          mkdir $out
          ln -s ${pkgs.etcd}/bin/etcd ${pkgs.kubernetes}/bin/kube-{apiserver,controller-manager} $out
        '';
      in
      {
        # The binaries and their images (nix/packages.nix), x86_64-linux
        # only, tagged with the revision; a dirty tree's ends in -dirty.
        packages = lib.optionalAttrs (system == "x86_64-linux") (import ./nix/packages.nix {
          inherit pkgs simKubernetes;
          rev = self.shortRev or self.dirtyShortRev or "unknown";
        }) // {
          docs = import ./nix/docs { inherit pkgs; docsLib = self.lib.docs; };
        };

        apps.docs-serve = {
          type = "app";
          program = lib.getExe (self.lib.docs.serve { inherit pkgs; });
        };

        checks.docs = self.packages.${system}.docs;

        checks.chart = pkgs.callPackage ./nix/chart-check.nix {
          inherit k8sSchemas;
          src = lib.cleanSource ./.;
          chart = "deploy/helm/ectobase";
          namespace = "ectobase-system";
          golden = "central pool";
        };

        # docs/reference is what make docs-reference writes.
        checks.docs-reference = (pkgs.callPackage ./nix/docs/reference.nix {
          inherit (import ./nix/packages.nix { inherit pkgs simKubernetes; rev = "docs"; }) ectobase;
        }).check;

        devShells.default = pkgs.mkShell {
          packages = with pkgs; [
            go
            golangci-lint
            gnumake
            git
            kubectl
            kind
            kubernetes-helm
            kubeconform
            buf
            protoc-gen-go
            protoc-gen-go-grpc
            tlaplus18 # TLC for make models (models/tla)
            distribution # the registry of pkg/ocidisk's tests
            qemu-utils # qemu-img, for the disks they push and pkg/ocidisk/qcow2
          ] ++ lib.optional stdenv.hostPlatform.isLinux util-linux; # prlimit, for pkg/ocidisk/qcow2
          # hack/test-chart.sh validates against these.
          ECTOBASE_K8S_SCHEMAS = k8sSchemas;
          ECTOBASE_SIM_KUBERNETES_BINARIES = simKubernetes;
        };

        # The protocol models alone (make models, CI): TLC, pinned by flake.lock.
        devShells.models = pkgs.mkShell {
          packages = with pkgs; [ tlaplus18 gnumake ];
        };
      });
}
