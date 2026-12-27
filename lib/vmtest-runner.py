# Runs a test with its machines in containers in the VM "runner" (vmtest.nix). The log of the test is
# what the VM writes to its serial console.
import os
import shlex

variables = {k: v for k, v in os.environ.items() if k.startswith("ECTOBASE_VMTEST_")}
runner.wait_for_unit("multi-user.target")
if binaries := variables.get("ECTOBASE_VMTEST_BIN"):
    runner.copy_from_host(binaries, binaries)
settings = " ".join(shlex.quote(f"{k}={v}") for k, v in variables.items())
status, _ = runner.execute(f"env {settings} vmtest-in-containers > /dev/ttyS0 2>&1", timeout=None)
assert status == 0, f"the test failed: {status}"
