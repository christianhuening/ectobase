// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package ectoctl_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestExtensions: a command that ectoctl does not have is a program in the PATH, which gets
// the arguments as they are, and whose exit status is the command's.
func TestExtensions(t *testing.T) {
	dir := t.TempDir()
	for name, mode := range map[string]os.FileMode{"ectoctl-hello": 0o755, "ectoctl-status": 0o755, "ectoctl-noprogram": 0o644} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\necho \"$0\" \"$#\" \"$@\"\nexit 7\n"), mode); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"hello", "--flag", "two words", "-h"}, 7, "ectoctl-hello 3 --flag two words -h"},
		{[]string{"help", "hello"}, 7, "ectoctl-hello 1 --help"},
		{[]string{"help"}, 0, "  hello       " + filepath.Join(dir, "ectoctl-hello")},
		{[]string{"--namespace", "x", "hello"}, 2, "takes its flags after its name"},
		{[]string{"noprogram"}, 2, `no program ectoctl-noprogram in the PATH`},
		{[]string{"../hello"}, 2, "there is no command"},
		// Its own commands come first.
		{[]string{"status"}, 2, "usage: ectoctl status VM"},
		{[]string{"help", "status"}, 0, "Status shows where a VM runs"},
	} {
		cmd := exec.Command(filepath.Join(binaries, "ectoctl"), c.args...)
		cmd.Env = append(os.Environ(), "PATH="+dir)
		out, _ := cmd.CombinedOutput()
		if code := cmd.ProcessState.ExitCode(); code != c.code || !strings.Contains(string(out), c.want) {
			t.Errorf("ectoctl %q returned %d, want %d and %q:\n%s", c.args, code, c.code, c.want, out)
		}
		if strings.Contains(string(out), "noprogram  ") {
			t.Errorf("a file that is no program is listed:\n%s", out)
		}
	}
}
