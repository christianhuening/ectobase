// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// flagSections are the sections of the values whose flags are a program's.
var flagSections = map[string]string{
	"controllerManager":     "ectobase-controller-manager",
	"cellAgent":             "ectobase-cell-agent",
	"cellScheduler":         "ectobase-cell-scheduler",
	"cellControllerManager": "ectobase-cell-controller-manager",
	"computelet":            "ectobase-computelet",
}

// chartPage renders the values of a chart.
func chartPage(file string) (*page, error) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s: no values", file)
	}
	p := newPage("chart.md", "Chart values", "Every value of ectobase's Helm chart, with its default")
	p.text("The chart [`deploy/helm/ectobase`](" + source + "deploy/helm/ectobase) installs central or one cell,\n" +
		"as [`apiserver.mode`](#apiserver-mode) says. A value is given by its whole path, as `--set` takes it.")
	values := doc.Content[0]
	paths := map[string]bool{}
	addPaths(paths, "", values)
	for i := 0; i < len(values.Content); i += 2 {
		key, value := values.Content[i], values.Content[i+1]
		name := key.Value
		p.heading(2, code(name), slug(name))
		pr := valueProse(paths, name)
		p.lines(pr.markdown(leadValue(commentOfKey(key), name)))
		if value.Kind != yaml.MappingNode || len(value.Content) == 0 {
			list, err := valueEntries(paths, name, "", key, value)
			if err != nil {
				return nil, err
			}
			p.entries(list)
			continue
		}
		list, err := valueEntries(paths, name, flagSections[name], nil, value)
		if err != nil {
			return nil, err
		}
		p.entries(list)
	}
	return p, nil
}

// valueEntries are the entries of the values below path. The flags of a program
// become one entry with a table, which links to the program's page.
func valueEntries(paths map[string]bool, path, program string, key, value *yaml.Node) ([]entry, error) {
	if key != nil { // a single value
		def, err := inlineYAML(value)
		return []entry{{name: path, facts: []string{"default " + code(def)}}}, err
	}
	pr := valueProse(paths, path)
	var list []entry
	above := "" // the comment of the value before, which may be about more than that
	for i := 0; i < len(value.Content); i += 2 {
		k, v := value.Content[i], value.Content[i+1]
		full := path + "." + k.Value
		doc := commentOfKey(k)
		if inline := strings.TrimSpace(strings.TrimPrefix(v.LineComment, "#")); inline != "" {
			doc = strings.TrimSpace(doc + "\n" + inline)
		}
		e := entry{name: full, anchor: slug(full), body: pr.markdown(leadValue(doc, k.Value))}
		if foot := uncommentYAML(v.FootComment + "\n" + k.FootComment); foot != "" {
			e.body = append(append(e.body, "", "```yaml"), append(strings.Split(k.Value+":\n"+foot, "\n"), "```")...)
		}
		if doc == "" && strings.Contains(above, k.Value) {
			prev := list[len(list)-1]
			e.body = []string{"See [" + code(prev.name) + "](#" + prev.anchor + ")."}
		} else {
			above = doc
		}
		if program != "" && k.Value == "flags" {
			e.facts = []string{"map of flag to value"}
			if len(e.body) > 0 {
				e.body = append(e.body, "")
			}
			rows, err := flagRows(program, v)
			if err != nil {
				return nil, err
			}
			e.body = append(e.body, rows...)
			list = append(list, e)
			continue
		}
		if v.Kind == yaml.MappingNode && len(v.Content) > 0 && v.Style&yaml.FlowStyle == 0 {
			if len(e.body) > 0 {
				e.facts = []string{"object"}
				list = append(list, e)
			}
			nested, err := valueEntries(paths, full, "", nil, v)
			if err != nil {
				return nil, err
			}
			list = append(list, nested...)
			continue
		}
		def, err := inlineYAML(v)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", full, err)
		}
		e.facts = []string{"default " + code(def)}
		list = append(list, e)
	}
	return list, nil
}

// addPaths collects the paths of the values that have an anchor.
func addPaths(paths map[string]bool, path string, value *yaml.Node) {
	if value.Kind != yaml.MappingNode || value.Style&yaml.FlowStyle != 0 || strings.HasSuffix(path, "flags.") {
		return
	}
	for i := 0; i < len(value.Content); i += 2 {
		full := path + value.Content[i].Value
		paths[full] = true
		addPaths(paths, full+".", value.Content[i+1])
	}
}

// valueProse links the values that a comment below path names by their path, or by
// the end of it.
func valueProse(paths map[string]bool, path string) prose {
	return prose{link: func(name string) string {
		for at := path; ; {
			if strings.Contains(name, ".") && paths[at+"."+name] {
				return "#" + slug(at+"."+name)
			}
			i := strings.LastIndex(at, ".")
			if i < 0 {
				break
			}
			at = at[:i]
		}
		if strings.Contains(name, ".") && paths[name] {
			return "#" + slug(name)
		}
		return ""
	}}
}

func flagRows(program string, flags *yaml.Node) ([]string, error) {
	notes := slices.ContainsFunc(flags.Content, func(n *yaml.Node) bool { return n.LineComment != "" })
	rows := []string{"| Flag | Default |", "| --- | --- |"}
	if notes {
		rows = []string{"| Flag | Default | |", "| --- | --- | --- |"}
	}
	for i := 0; i < len(flags.Content); i += 2 {
		k, v := flags.Content[i], flags.Content[i+1]
		def, err := inlineYAML(v)
		if err != nil {
			return nil, err
		}
		row := "| [" + code(k.Value) + "](cli/" + program + ".md#" + k.Value + ") | " + code(def) + " |"
		if notes {
			row += " " + (prose{}).line(strings.TrimSpace(strings.TrimPrefix(v.LineComment, "#"))) + " |"
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// inlineYAML is a value on one line, as in the file.
func inlineYAML(v *yaml.Node) (string, error) {
	n := *v
	n.HeadComment, n.LineComment, n.FootComment = "", "", ""
	if n.Kind != yaml.ScalarNode {
		n.Style = yaml.FlowStyle
	}
	raw, err := yaml.Marshal(&n)
	return strings.TrimSpace(string(raw)), err
}

func commentOfKey(k *yaml.Node) string {
	// A blank line parts a comment about what follows from an earlier one.
	return uncommentYAML(k.HeadComment)
}

// uncommentYAML removes the # that begins each line.
func uncommentYAML(s string) string {
	var b strings.Builder
	for line := range strings.Lines(s) {
		b.WriteString(strings.TrimPrefix(strings.TrimPrefix(line, "#"), " "))
	}
	return strings.TrimSpace(b.String())
}

// leadValue shows the name that a comment begins with as code, and drops it from
// "name: text".
func leadValue(doc, name string) string {
	if strings.HasPrefix(doc, name) {
		return lead(doc, name, name)
	}
	return doc
}
