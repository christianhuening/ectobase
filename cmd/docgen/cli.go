// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// binary is a program of cmd/ with a page.
type binary struct {
	name        string
	description string
	about       string
	commands    []command
	// own are the flags to list of a program that also has those of a library,
	// next to the ones that the chart sets.
	own []string
	// cobra is a program made with that: its help says all that the page has.
	cobra bool
}

// command is a subcommand, or the program itself if it has no name.
type command struct {
	name  string
	about string
	usage string // instead of the one in its help
}

// The programs, in the order of the overview.
var binaries = []binary{
	{name: "ectobase-apiserver", description: "Serves ectobase's API, in central or in a cell",
		about: "In central it is an aggregated API server behind the cluster's kube-apiserver. In a cell it stands\n" +
			"alone, with its own certificates.",
		commands: []command{{usage: "ectobase-apiserver --mode=central|cell [flags]"}}, own: []string{"mode", "console-limit"}},
	{name: "ectobase-controller-manager", description: "Places Machines on cells, and moves and recovers them between cells",
		about: "It runs in central.", commands: []command{{}}},
	{name: "ectobase-cell-agent", description: "Connects one cell to central",
		about:    "It runs in the cell: it delivers what central assigned to the cell, and reports back.",
		commands: []command{{}}},
	{name: "ectobase-cell-scheduler", description: "Binds the instances of a cell to its hosts",
		about: "It runs in the cell.",
		commands: []command{{}, {name: "restore-quarantine", about: "Quarantines every host before a cell goes on from a backup of its etcd. The script\n" +
			"`hack/cell-restore-quarantine.sh` runs it."}}},
	{name: "ectobase-cell-controller-manager", description: "Watches a cell's hosts, and recovers and drains its Machines",
		about: "It runs in the cell.", commands: []command{{}}},
	{name: "ectobase-computelet", description: "Runs the Machines of one host",
		about: "It runs on each host, and calls the host's machine runtime and its volume and network plugins.",
		commands: []command{{},
			{name: "journal init", about: "Makes the operation journal of a new host. A computelet needs one to start."},
			{name: "journal resolve", about: "Records what an operator found out about an operation of the journal whose outcome is unknown."}}},
	{name: "ectobase-volumeprovider", description: "Connects a storage backend's VolumeRuntime to central and the cells",
		about: "It is the generic provider for one VolumePool. A storage provider runs it next to its\n" +
			"[VolumeRuntime](../eri/volume-runtime.md), or uses the package `pkg/volumeprovider`. It has no\n" +
			"published image ([Write a provider](../../providers/index.md#what-you-write)).",
		commands: []command{{}}},
	{name: "ectobase-networkprovider", description: "Connects a network backend's NetworkRuntime to central and the cells",
		about: "It serves one NetworkPlugin, without anything to allocate, and is only for tests. A network\n" +
			"provider uses the package `pkg/networkprovider`, with hooks of its own.",
		commands: []command{{}}},
	{name: "ectoctl", description: "Shows and changes VMs, cells and hosts from the command line", cobra: true,
		about: "[Use ectoctl](../../get-started/ectoctl.md) shows it by task."},
	{name: "ectoctl-sim", description: "Runs a simulated environment on your machine",
		about: "It starts the real central, cells and computelets, with simulated machine runtimes, networks and\n" +
			"storage. It is experimental.",
		commands: []command{
			{name: "up", about: "Starts an environment, and stops it on Ctrl-C."},
			{name: "run", about: "Starts an environment, checks it with scenarios, and stops it. Without a SCENARIO it runs all of them.",
				usage: "ectoctl-sim run [flags] [SCENARIO...]"},
			{name: "ctl", about: "Breaks and repairs parts of a running environment."}}},
}

// cliFlag is a flag as a program's help shows it.
type cliFlag struct {
	name, typ, value, help string
}

// cliPages renders the page of every program in root/cmd. bin has the programs,
// charts the renders of the chart.
func cliPages(root, bin, charts string) ([]*page, error) {
	dirs, err := filepath.Glob(filepath.Join(root, "cmd", "ecto*"))
	if err != nil {
		return nil, err
	}
	for _, d := range dirs {
		if !slices.ContainsFunc(binaries, func(b binary) bool { return b.name == filepath.Base(d) }) {
			return nil, fmt.Errorf("%s has no page: add it to binaries", d)
		}
	}
	index := newPage("cli/index.md", "Command line", "The programs of ectobase and their flags")
	index.text("Each page lists the flags of one program with their defaults. The [chart](../chart.md) sets those of\n" +
		"the deployed ones.")
	var rows [][]string
	var pages []*page
	for _, b := range binaries {
		p := newPage("cli/"+b.name+".md", b.name, b.description)
		p.text("%s.", b.description)
		p.text("%s", b.about)
		if b.cobra {
			if err := cobraSections(p, b, bin); err != nil {
				return nil, fmt.Errorf("%s: %w", b.name, err)
			}
		}
		for _, c := range b.commands {
			if err := commandSection(p, b, c, bin, charts); err != nil {
				return nil, fmt.Errorf("%s: %w", strings.TrimSpace(b.name+" "+c.name), err)
			}
		}
		pages = append(pages, p)
		rows = append(rows, []string{"[" + code(b.name) + "](" + b.name + ".md)", b.description + "."})
	}
	index.table([]string{"Program", "What it does"}, rows)
	return append(pages, index), nil
}

func commandSection(p *page, b binary, c command, bin, charts string) error {
	args := []string{"--help"}
	prefix, level := "", 2
	if c.name != "" {
		args = append(strings.Fields(c.name), "--help")
		prefix, level = slug(c.name)+"-", 3
		p.heading(2, code(b.name+" "+c.name), slug(c.name))
		p.text("%s", c.about)
	}
	text, err := help(filepath.Join(bin, b.name), args...)
	if err != nil {
		return err
	}
	usage, flags := parseHelp(text)
	if c.usage != "" {
		usage = c.usage
	}
	if len(flags) == 0 {
		return fmt.Errorf("its help lists no flags:\n%s", text)
	}
	if usage == "" {
		usage = b.name + " " + c.name + " [flags]"
	}
	p.text("```text\n%s\n```", usage)
	if b.own != nil {
		set, err := chartFlags(charts, b.name)
		if err != nil {
			return err
		}
		all := flags
		flags = slices.DeleteFunc(slices.Clone(all), func(f cliFlag) bool { return !slices.Contains(b.own, f.name) && !set[f.name] })
		p.heading(level, "Flags", "flags")
		p.text("These are the program's own flags and the ones that the chart sets. It also takes the other flags of\n"+
			"every Kubernetes API server, %d in all, which `%s --help` lists and the\n"+
			"[kube-apiserver's reference](https://kubernetes.io/docs/reference/command-line-tools-reference/kube-apiserver/)\n"+
			"explains. The chart's `apiserver.extraArgs` passes them on.", len(all), b.name)
		p.flags(flags, "")
		return nil
	}
	logging := func(f cliFlag) bool { return strings.HasPrefix(f.name, "zap-") }
	if c.name == "" {
		p.heading(level, "Flags", "flags")
	}
	p.flags(slices.DeleteFunc(slices.Clone(flags), logging), prefix)
	if slices.ContainsFunc(flags, logging) {
		p.heading(level, "Logging flags", "logging-flags")
		p.flags(slices.DeleteFunc(slices.Clone(flags), func(f cliFlag) bool { return !logging(f) }), prefix)
	}
	return nil
}

func (p *page) flags(flags []cliFlag, prefix string) {
	pr := prose{}
	var list []entry
	for _, f := range flags {
		e := entry{name: "--" + f.name, anchor: prefix + f.name}
		if f.typ != "" {
			e.facts = append(e.facts, f.typ)
		}
		text, required := strings.CutSuffix(strings.TrimSuffix(f.help, "."), " (required)")
		if required {
			e.facts = append(e.facts, "**required**")
			f.help = text + "."
		}
		if f.value != "" {
			e.facts = append(e.facts, "default "+code(f.value))
		}
		e.body = pr.markdown(strings.ReplaceAll(f.help, "\n", " "))
		list = append(list, e)
	}
	p.entries(list)
}

// help runs a program for its help, in a directory of its own, as an API server
// makes itself certificates there.
func help(program string, args ...string) (string, error) {
	program, err := filepath.Abs(program)
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp("", "docgen")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	cmd := exec.Command(program, args...)
	cmd.Dir = dir
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%w\n%s", err, out.String())
	}
	return out.String(), nil
}

var (
	// goFlag begins a flag in the help of Go's flag package.
	goFlag = regexp.MustCompile(`^  -([\w-]+)(?: ([\w-]+))?(?:\t(.*))?$`)
	// pFlag is one in that of pflag.
	pFlag = regexp.MustCompile(`^\s+(?:-\w, )?(?:    )?--([\w-]+)(\[=true\|false\])?(?: (\S+))?(?:\s{2,}(.*))?$`)
	// logLine is a line that a program logs before its help.
	logLine = regexp.MustCompile(`^[IWEF]\d{4} `)
	// flagDefault is the default at the end of a flag's help, from either.
	flagDefault = regexp.MustCompile(`(?s)\s*\(default (.*)\)$`)
)

// parseHelp returns the usage of a help text, without its flags, and the flags.
func parseHelp(text string) (usage string, flags []cliFlag) {
	var before []string
	for line := range strings.Lines(text) {
		line = strings.TrimRight(line, "\n")
		if m := goFlag.FindStringSubmatch(line); m != nil {
			flags = append(flags, cliFlag{name: m[1], typ: m[2], help: m[3]})
			continue
		}
		if m := pFlag.FindStringSubmatch(line); m != nil {
			flags = append(flags, cliFlag{name: m[1], typ: m[3], help: m[4]})
			continue
		}
		if len(flags) > 0 {
			if t := strings.TrimSpace(line); t != "" {
				last := &flags[len(flags)-1]
				last.help = strings.TrimSpace(last.help + "\n" + t)
			}
			continue
		}
		before = append(before, line)
	}
	for i := range flags {
		f := &flags[i]
		if m := flagDefault.FindStringSubmatch(f.help); m != nil {
			f.help = strings.TrimSuffix(f.help, m[0])
			// The files that an API server makes itself are no default to name.
			if f.value = strings.Trim(m[1], `"`); strings.HasPrefix(f.value, "apiserver.local.config/") {
				f.value = ""
			}
		}
		switch f.typ {
		case "strings", "stringArray":
			f.typ = "list of string"
		case "":
			f.typ = "boolean"
			if f.value == "" {
				f.value = "false"
			}
		case "value":
			f.typ = ""
		}
	}
	before = slices.DeleteFunc(before, logLine.MatchString)
	// The titles above the flags say nothing.
	for len(before) > 0 {
		if l := strings.TrimSpace(before[len(before)-1]); l != "" && l != "Flags:" && !strings.HasPrefix(l, "Usage of ") {
			break
		}
		before = before[:len(before)-1]
	}
	return strings.TrimSpace(wrapUsage(strings.TrimPrefix(strings.Join(before, "\n"), "usage: "))), flags
}

// wrapUsage leaves out the optional flags of a usage line, which the page lists, and
// breaks it before it gets too wide for a page.
func wrapUsage(usage string) string {
	if strings.Contains(usage, "\n") || !strings.Contains(usage, " [--") {
		return usage
	}
	usage = usage[:strings.Index(usage, " [--")] + " [flags]"
	words := strings.Fields(usage)
	wrapped, width := words[0], len(words[0])
	for _, w := range words[1:] {
		sep := " "
		if width+len(w) > 80 {
			sep, width = "\n    ", 3
		}
		wrapped += sep + w
		width += 1 + len(w)
	}
	return wrapped
}

var argument = regexp.MustCompile(`^\s*- "?--([\w-]+)`)

// chartFlags are the flags that the chart's renders in dir give a program: the
// arguments in the containers whose image has its name.
func chartFlags(dir, program string) (map[string]bool, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.golden.yaml"))
	if err != nil {
		return nil, err
	}
	set := map[string]bool{}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		for doc := range strings.SplitSeq(string(raw), "\n---") {
			if !strings.Contains(doc, "/"+program+":") {
				continue
			}
			for line := range strings.Lines(doc) {
				if m := argument.FindStringSubmatch(line); m != nil {
					set[m[1]] = true
				}
			}
		}
	}
	if len(set) == 0 {
		return nil, fmt.Errorf("no render of the chart in %s runs %s", dir, program)
	}
	return set, nil
}
