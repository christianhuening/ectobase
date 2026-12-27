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
      # The tests with several machines, theirs and ours.
      lib.vmtest = import ./lib/vmtest.nix;
      # The cert-manager that the tests install, ours and those of ectobase-e2e.
      lib.certManager = import ./nix/cert-manager.nix;
      # The API server and etcd of the tests (KUBEBUILDER_ASSETS).
      lib.envtest = import ./nix/envtest.nix;
    } // flake-utils.lib.eachDefaultSystem (system:
      let
        pkgs = import nixpkgs { inherit system; };
        lib = pkgs.lib;
        k8sSchemas = pkgs.callPackage ./nix/k8s-schemas.nix { };
        # What the simulator (cmd/ectoctl-sim) runs of Kubernetes, without the
        # rest of it.
        simKubernetes = pkgs.runCommand "ectoctl-sim-kubernetes" { } ''
          mkdir $out
          ln -s ${pkgs.etcd}/bin/etcd ${pkgs.kubernetes}/bin/kube-{apiserver,controller-manager} $out
        '';
        packages = import ./nix/packages.nix {
          inherit pkgs simKubernetes;
          rev = self.shortRev or self.dirtyShortRev or "unknown";
        };
        # A program of the working tree, for this repository's own shell: Nix would build it
        # anew before each shell after a change of any file.
        fromTree = name: pkgs.writeShellScriptBin name ''
          root=$(git -C "''${ECTOBASE_SOURCE:-.}" rev-parse --show-toplevel) || exit 1
          go build -C "$root" -o "$root/bin/" ./cmd/${name} || exit 1
          exec "$root/bin/${name}" "$@"
        '';
      in
      {
        # The binaries and their images (nix/packages.nix), x86_64-linux
        # only, tagged with the revision; a dirty tree's ends in -dirty.
        # ectoctl is for every machine that somebody sits at.
        packages = (if system == "x86_64-linux" then packages else { inherit (packages) ectoctl; }) // {
          docs = import ./nix/docs { inherit pkgs; docsLib = self.lib.docs; };
          # For hack/cert-manager-smoke.sh.
          cert-manager = let cm = self.lib.certManager { inherit pkgs; }; in
            pkgs.linkFarm "cert-manager" ({ "cert-manager.yaml" = cm.manifest; }
              // lib.mapAttrs' (name: lib.nameValuePair "images/${name}.tar") cm.images);
        };

        apps.docs-serve = {
          type = "app";
          program = lib.getExe (self.lib.docs.serve { inherit pkgs; });
        };

        checks.docs = self.packages.${system}.docs;

        # make test-vmtest runs it, with VMs and with containers.
        checks.vm-library = import ./nix/vmtest { inherit pkgs; inherit (self.lib) vmtest; };

        checks.chart = pkgs.callPackage ./nix/chart-check.nix {
          inherit k8sSchemas;
          src = lib.cleanSource ./.;
          chart = "deploy/helm/ectobase";
          namespace = "ectobase-system";
          golden = "central cell";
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
            jq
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
            (fromTree "ectoctl")
            (fromTree "ectoctl-sim")
          ] ++ lib.optionals stdenv.hostPlatform.isLinux [
            util-linux # prlimit, for pkg/ocidisk/qcow2
            (self.lib.vmtest.program { inherit pkgs; })
          ];
          # hack/test-chart.sh validates against these.
          ECTOBASE_K8S_SCHEMAS = k8sSchemas;
          KUBEBUILDER_ASSETS = self.lib.envtest { inherit pkgs; };
          ECTOBASE_SIM_KUBERNETES_BINARIES = simKubernetes;
          shellHook = ''
            export ECTOBASE_SOURCE=$(git rev-parse --show-toplevel 2> /dev/null)
          '';
        };

        # The protocol models alone (make models, CI): TLC, pinned by flake.lock.
        devShells.models = pkgs.mkShell {
          packages = with pkgs; [ tlaplus18 gnumake ];
        };
      });
}
