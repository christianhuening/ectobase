// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReport(t *testing.T) {
	line := func(cpu string, writes string) string {
		return `{"Row":"disk cost","Phase":"start","Machine":{"CPU":"` + cpu + `"}}` + "\n" +
			`{"Row":"disk cost","Phase":"attach","Cells":2,"Hosts":8,"VMs":1,"Machine":{"CPU":"` + cpu + `","Load":"3"},` +
			`"Disks":{"N":4,"Took":{"attach":{"N":4,"P50":0.5,"P99":1}},"Requests":{"central read":2,"central write":` + writes + `}}}` + "\n" +
			`{"Row":"disk moves","Phase":"between cells","Central":{"PerMove":90},"Moves":{"Rate":1,"Pending":2,"Total":{"N":3,"P50":4,"P99":5}}}` + "\n"
	}
	dir := t.TempDir()
	file := func(name, s string) string {
		f := filepath.Join(dir, name)
		if err := os.WriteFile(f, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		return f
	}
	now, old, elsewhere := file("now", line("A", "3")), file("old", line("A", "7")), file("elsewhere", line("B", "7"))
	for _, tt := range []struct {
		args []string
		want string
		not  string
	}{
		{[]string{now}, "2 r, 3 w", "->"},
		{[]string{now}, "move at 1 a second, 2 late, 4.00 / 5.00", "start"},
		{[]string{now, old}, "2 r, 7 w -> 2 r, 3 w", "different machines"},
		{[]string{now, elsewhere}, "different machines", "start"},
	} {
		b := &strings.Builder{}
		if err := run(b, tt.args); err != nil {
			t.Fatal(err)
		}
		if got := b.String(); !strings.Contains(got, tt.want) || strings.Contains(got, tt.not) {
			t.Errorf("run(%v) printed %q; want %q in it, and not %q", tt.args, got, tt.want, tt.not)
		}
	}
	if err := run(&strings.Builder{}, []string{file("none", `{"Row":"growth"}`)}); err == nil {
		t.Error("a file without results of disks is no error")
	}
}
