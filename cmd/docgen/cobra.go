// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// cobraHelp is what the help of a command says that is made with cobra.
type cobraHelp struct {
	about    []string // paragraphs
	usage    string
	examples string
	commands []string
	flags    []cliFlag // without those of every command, but for the program itself
}

// subcommand is one in the list of a help.
var subcommand = regexp.MustCompile(`^  ([a-z][\w-]*)\s{2,}\S`)

func parseCobra(text string) (cobraHelp, error) {
	about, rest, ok := strings.Cut(text, "\nUsage:\n")
	if !ok {
		return cobraHelp{}, fmt.Errorf("its help has no usage:\n%s", text)
	}
	h := cobraHelp{about: strings.Split(strings.TrimSpace(about), "\n\n")}
	// The parts are apart by an empty line, and each begins with its title.
	for i, part := range strings.Split("Usage:\n"+rest, "\n\n") {
		title, body, _ := strings.Cut(strings.Trim(part, "\n"), "\n")
		switch {
		case i == 0:
			for line := range strings.Lines(body) {
				// A command with others below it does nothing by itself.
				if line = strings.TrimSpace(line); h.usage == "" || strings.HasSuffix(line, " [command]") {
					h.usage = line
				}
			}
		case title == "Examples:":
			for line := range strings.Lines(body) {
				h.examples += strings.TrimPrefix(line, "  ")
			}
		case title == "Flags:":
			_, h.flags = parseHelp(body)
			h.flags = slices.DeleteFunc(h.flags, func(f cliFlag) bool { return f.name == "help" })
		case title == "Global Flags:":
		default:
			for line := range strings.Lines(body) {
				if m := subcommand.FindStringSubmatch(line); m != nil && m[1] != "help" && m[1] != "completion" {
					h.commands = append(h.commands, m[1])
				}
			}
		}
	}
	return h, nil
}

// cobraSections renders the command name of b, or b itself without one, and all below it.
func cobraSections(p *page, b binary, bin string, name ...string) error {
	text, err := help(filepath.Join(bin, b.name), append(slices.Clone(name), "--help")...)
	if err != nil {
		return err
	}
	h, err := parseCobra(text)
	if err != nil {
		return err
	}
	prefix := ""
	if len(name) > 0 {
		full := strings.Join(name, " ")
		prefix = slug(full) + "-"
		p.heading(2, code(b.name+" "+full), slug(full))
	}
	for _, paragraph := range h.about {
		p.text("%s", strings.Join(prose{}.markdown(paragraph), "\n"))
	}
	p.text("```text\n%s\n```", h.usage)
	if h.examples != "" {
		p.text("```bash\n%s\n```", strings.TrimSpace(h.examples))
	}
	if len(name) == 0 {
		p.heading(2, "Flags of every command", "flags")
	}
	if len(h.flags) > 0 {
		p.flags(h.flags, prefix)
	}
	for _, c := range h.commands {
		if err := cobraSections(p, b, bin, append(slices.Clone(name), c)...); err != nil {
			return fmt.Errorf("%s: %w", c, err)
		}
	}
	return nil
}
