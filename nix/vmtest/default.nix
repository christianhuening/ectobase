# The test of lib/vmtest.nix: what the machines of a test can do, whether they are VMs or containers.
{ pkgs, vmtest }:
let
  host = {
    virtualisation.memorySize = 1024;
    virtualisation.diskSize = 1024;
    boot.kernelModules = [ "dm_mod" "loop" "rbd" "sch_netem" "tun" ];
    environment.systemPackages = with pkgs; [ iproute2 keyutils lvm2 nftables python3 util-linux ];
    systemd.services.same-name.serviceConfig.ExecStart = "${pkgs.coreutils}/bin/sleep infinity";
  };
in
vmtest.mkTest {
  inherit pkgs;
  name = "library";
  machines = {
    hosta.imports = [ host { boot.kernel.sysctl."net.ipv4.ip_forward" = 1; } ];
    hostb = host;
  };
  testScript = builtins.readFile ./library.py;
}
