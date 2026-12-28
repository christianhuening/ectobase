import os

with subtest("The script sees the variables ECTOBASE_VMTEST_*"):
    assert os.environ.get("ECTOBASE_VMTEST_GREETING") == "two words", "ECTOBASE_VMTEST_GREETING is " + repr(os.environ.get("ECTOBASE_VMTEST_GREETING"))

start_all()
hosts = [hosta, hostb]
for h in hosts:
    h.wait_for_unit("multi-user.target")

with subtest("The machines reach each other"):
    hosta.succeed("ping -c 1 -W 5 hostb")
    hostb.succeed("ping -c 1 -W 5 hosta")

with subtest("Each has a systemd of its own, and is a run of its own"):
    for h in hosts:
        h.succeed("systemctl start same-name")
    process = "test -d /proc/$(systemctl show -p MainPID --value same-name)/task && systemctl show -p MainPID --value same-name"
    before = hostb.succeed(process)
    hosta.succeed("systemctl stop same-name")
    assert hostb.succeed(process) == before, "the unit of hostb went with the one of hosta"
    boots = {h.succeed("cat /proc/sys/kernel/random/boot_id") for h in hosts}
    assert len(boots) == 2, f"the machines have the boot IDs {boots}"

with subtest("The log takes a long text, whatever a program does to its error output"):
    hosta.succeed("python3 -c 'import os; os.set_blocking(2, False)'")
    hosta.log("." * 2**20)

with subtest("The settings of its network are its own"):
    forwards = [h.succeed("cat /proc/sys/net/ipv4/ip_forward").strip() for h in hosts]
    assert forwards == ["1", "0"], f"net.ipv4.ip_forward is {forwards}"

# As the virtual CPU of a VM, which is what the hosts are for.
KVM = """
import fcntl
KVM_CREATE_VM, KVM_CREATE_VCPU = 0xAE01, 0xAE41
with open("/dev/kvm", "rb+", buffering=0) as kvm:
    fcntl.ioctl(fcntl.ioctl(kvm, KVM_CREATE_VM, 0), KVM_CREATE_VCPU, 0)
"""

with subtest("Each can do what a host does"):
    for h in hosts:
        h.succeed(f"python3 -c '{KVM}'")
        h.succeed("ip tuntap add tap0 mode tap && ip link set tap0 up")
        h.succeed("tc qdisc add dev eth1 root netem delay 1ms && tc qdisc del dev eth1 root")
        h.succeed("nft add table inet vmtest && nft list table inet vmtest")
        h.succeed("test -w /sys/bus/rbd/add && keyctl add user vmtest secret @s")
        h.succeed("echo 1 > /sys/kernel/tracing/events/block/enable && echo 0 > /sys/kernel/tracing/events/block/enable")
        # A disk of 8 MiB, under a name that no other machine has: they may share a kernel.
        name = f"vmtest-{h.name}"
        h.succeed("truncate -s 8M /disk && losetup --find --show /disk > /loop")
        h.succeed(f"echo 0 $(blockdev --getsz $(cat /loop)) linear $(cat /loop) 0 | dmsetup create --noudevsync {name}")
        dm = "/dev/dm-" + h.succeed(f"dmsetup info -c --noheadings -o minor {name}").strip()
        h.succeed(f"echo {h.name} | dd of={dm} bs=4096 conv=sync oflag=direct && grep -a {h.name} /disk")
        # The host's udev may be reading it just then.
        h.succeed(f"dmsetup remove --retry --noudevsync {name} && losetup -d $(cat /loop)")

with subtest("A module that a machine names is there"):
    # Ubuntu has some of them in the kernel itself. Those have no /sys/module unless they take parameters.
    builtin = "tr - _ < /lib/modules/$(uname -r)/modules.builtin | grep -q /$m.ko$"
    for h in hosts:
        h.succeed(f"for m in dm_mod loop rbd sch_netem tun; do test -d /sys/module/$m || {builtin} || {{ echo $m; exit 1; }}; done")
