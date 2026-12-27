// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/prototext"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	"k8s.io/apimachinery/pkg/util/validation/field"

	computeinstall "github.com/ectobase/ectobase/api/compute/install"
	storageinstall "github.com/ectobase/ectobase/api/storage/install"
)

// golden compares a page with testdata/file. UPDATE_GOLDEN=1 rewrites it.
func golden(t *testing.T, file, got string) {
	t.Helper()
	file = filepath.Join("testdata", file)
	if os.Getenv("UPDATE_GOLDEN") != "" {
		if err := os.WriteFile(file, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("%s differs (UPDATE_GOLDEN=1 rewrites it), got:\n%s", file, got)
	}
}

func TestAPIPage(t *testing.T) {
	pkg, err := parseGo("testdata/demo", nil)
	if err != nil {
		t.Fatal(err)
	}
	group := apiGroup{name: "demo", description: "Pools", intro: "A user writes a **Pool**."}
	a := &apiPage{page: newPage("api/demo.md", "Demo API", "Pools"), group: group, pkg: pkg}
	if err := a.collect(nil, map[string]*goPackage{"demo": pkg}, nil); err != nil {
		t.Fatal(err)
	}
	if err := a.render(); err != nil {
		t.Fatal(err)
	}
	golden(t, "demo.md", a.b.String())
}

func TestERIPage(t *testing.T) {
	text, err := os.ReadFile("testdata/eri.txtpb")
	if err != nil {
		t.Fatal(err)
	}
	set := &descriptorpb.FileDescriptorSet{}
	if err := prototext.Unmarshal(text, set); err != nil {
		t.Fatal(err)
	}
	raw, err := proto.Marshal(set)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "eri.binpb")
	if err := os.WriteFile(file, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	x, err := readERI(file)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(eriPages, func(p eriPage) bool { return p.pkg == "networkplugin" })
	golden(t, "eri.md", x.page(eriPages[i], x.files["networkplugin"]).b.String())
}

func TestChartPage(t *testing.T) {
	p, err := chartPage("testdata/values.yaml")
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "chart.md", p.b.String())
}

// The examples are manifests that the API takes.
func TestExamples(t *testing.T) {
	scheme := runtime.NewScheme()
	computeinstall.Install(scheme)
	storageinstall.Install(scheme)
	decoder := serializer.NewCodecFactory(scheme, serializer.EnableStrict).UniversalDecoder()
	files, err := examples.ReadDir("examples")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		raw, err := examples.ReadFile("examples/" + f.Name())
		if err != nil {
			t.Fatal(err)
		}
		// Decoded to the internal type, which has the validation.
		obj, _, err := decoder.Decode(raw, nil, nil)
		if err != nil {
			t.Errorf("%s: %v", f.Name(), err)
			continue
		}
		v, ok := obj.(interface {
			Validate(ctx context.Context) field.ErrorList
		})
		if !ok {
			t.Errorf("%s: %T has no validation", f.Name(), obj)
			continue
		}
		if errs := v.Validate(context.Background()); len(errs) > 0 {
			t.Errorf("%s: %v", f.Name(), errs.ToAggregate())
		}
	}
}

func TestParseHelp(t *testing.T) {
	for _, tt := range []struct {
		name, text, usage string
		flags             []cliFlag
	}{{
		name: "Go's flag",
		text: "usage: x --name=NAME [--count=2]\n\nFlags:\n  -count int\n    \tHow many. (default 2)\n  -fast\n    \tNo waiting.\n" +
			"  -label value\n    \tA label;\n    \trepeat it.\n  -name string\n    \tIts name (required).\n",
		usage: "x --name=NAME [flags]",
		flags: []cliFlag{{"count", "int", "2", "How many."}, {"fast", "boolean", "false", "No waiting."},
			{"label", "", "", "A label;\nrepeat it."}, {"name", "string", "", "Its name (required)."}},
	}, {
		name: "pflag",
		text: "I1227 09:54:01.000000   1 log.go:1] made a certificate\nServes.\n\nUsage:\n  x [flags]\n\nMain flags:\n\n" +
			"      --cert-dir string        The directory. (default \"apiserver.local.config/certificates\")\n" +
			"  -h, --help                   help for x\n      --servers strings        The servers,\n                in order.\n" +
			"      --wait duration          How long. (default 1m0s)\n",
		usage: "Serves.\n\nUsage:\n  x [flags]\n\nMain flags:",
		flags: []cliFlag{{"cert-dir", "string", "", "The directory."}, {"help", "boolean", "false", "help for x"},
			{"servers", "list of string", "", "The servers,\nin order."}, {"wait", "duration", "1m0s", "How long."}},
	}} {
		usage, flags := parseHelp(tt.text)
		if usage != tt.usage {
			t.Errorf("%s: usage %q, want %q", tt.name, usage, tt.usage)
		}
		if !slices.Equal(flags, tt.flags) {
			t.Errorf("%s: flags\n%q, want\n%q", tt.name, flags, tt.flags)
		}
	}
}

func TestInline(t *testing.T) {
	p := prose{
		names:  map[string]string{"MaxHosts": "maxHosts", "ReasonGone": "Gone"},
		hidden: map[string]bool{"checkHosts": true},
		link: func(name string) string {
			if name == "Host.uid" {
				return "#host-uid"
			}
			return ""
		},
	}
	for in, want := range map[string]string{
		"": "",
		"It is gone (cell-controllers spec §3.4, §12).": "It is gone.",
		"It is gone (ERI spec §3; also late).":          "It is gone (also late).",
		"An epoch (a counter, ERI spec §7.2) is one.":   "An epoch (a counter) is one.",
		"At most MaxHosts (checkHosts).":                "At most `maxHosts`.",
		"See Host.uid.":                                 "See [`Host.uid`](#host-uid).",
		"a_b, x*y and {{ x }}, a < b":                   "`a_b`, x\\*y and &#123;&#123; x &#125;&#125;, a &lt; b",
		"--probe-period=5s and spec.size":               "`--probe-period=5s` and `spec.size`",
		"<name>-cell-agent of <pod UID>":                "`<name>-cell-agent` of `<pod UID>`",
		"`{{ .x }}` or \"small\"":                       "<code>&#123;&#123; .x &#125;&#125;</code> or `small`",
		"Gone (\"Gone\"), gRPC, https://x.io/y.":        "`Gone`, gRPC, <https://x.io/y>.",
		"It is \"\", \"<a b>-c\".":                      "It is `\"\"`, `<a b>-c`.",
		"Ready=False with ReasonGone":                   "`Ready=False` with `Gone`",
	} {
		if got := p.inline(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestLead(t *testing.T) {
	for in, want := range map[string]string{
		"":                                    "",
		"ReasonGone: the host left.":          "The host left.",
		"ReasonGone: `x` left.":               "`x` left.",
		"ReasonGone says it.":                 "`Gone` says it.",
		"ReasonGone (Ready False): it left.":  "`Ready=False`: it left.",
		"ReasonGone (False):\nit left.":       "`False`: it left.",
		"Something else than ReasonGone.":     "Something else than ReasonGone.",
		"ReasonGoneAway is another constant.": "ReasonGoneAway is another constant.",
	} {
		if got := lead(in, "ReasonGone", "Gone"); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// Old pages go, and what somebody wrote beside them stays.
func TestWrite(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "api"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"index.md", "api/old.md"} {
		if err := os.WriteFile(filepath.Join(dir, f), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := write(dir, []*page{newPage("api/new.md", "New", "x"), newPage("chart.md", "Chart", "x")}); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, pattern := range []string{"*.md", "api/*.md"} {
		files, err := filepath.Glob(filepath.Join(dir, pattern))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			got = append(got, strings.TrimPrefix(f, dir+"/"))
		}
	}
	if want := []string{"chart.md", "index.md", "api/new.md"}; !slices.Equal(got, want) {
		t.Errorf("the pages are %q, want %q", got, want)
	}
}
