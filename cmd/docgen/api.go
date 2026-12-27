// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"embed"
	"fmt"
	"go/ast"
	"path/filepath"
	"slices"
	"strings"
)

// examples are manifests of the kinds, <kind>.yaml in lower case. A test creates
// them in the API's own types and validates them.
//
//go:embed examples/*.yaml
var examples embed.FS

// apiGroup is a group of the API: a directory below api/ and a page.
type apiGroup struct {
	name        string
	description string
	intro       string
	// kinds come first, in this order. Others follow as the source has them.
	kinds []string
}

var apiGroups = []apiGroup{
	{
		name:        "compute",
		description: "Machines, their classes and the cells they run in",
		intro: "A user writes a **Machine**. An operator offers **MachineClasses** and registers each cell as a\n" +
			"**ComputeCell**. Central serves this group.",
		kinds: []string{"Machine", "MachineClass", "ComputeCell"},
	},
	{
		name:        "storage",
		description: "Volumes, their classes and the pools they are on",
		intro: "A user writes a **Volume**. An operator offers **VolumeClasses** and registers each storage\n" +
			"backend as a **VolumePool**, whose status its provider reports. Central serves this group.",
		kinds: []string{"Volume", "VolumeClass", "VolumePool"},
	},
	{
		name:        "networking",
		description: "The classes of network attachments and the providers behind them",
		intro: "A Machine's interface names a **NetworkAttachmentClass**, which an operator offers. An operator\n" +
			"registers each network provider as a **NetworkPlugin**. Networks themselves are objects of the\n" +
			"provider's own API. Central serves this group.",
		kinds: []string{"NetworkAttachmentClass", "NetworkPlugin"},
	},
	{
		name:        "runtime",
		description: "The objects that ectobase's components and the providers exchange",
		intro: "!!! info \"Not an API for users\"\n" +
			"    ectobase's components and the providers write these objects to each other. Users write the\n" +
			"    kinds of the [compute](compute.md) and [storage](storage.md) groups. Operators read these\n" +
			"    objects to find out where a Machine is stuck. The few fields and annotations that an operator\n" +
			"    sets say so.\n\n" +
			"For each epoch of a Machine there is a **MachineInstance**, with a **VolumeAttachment** per volume\n" +
			"and a **NetworkAttachment** per interface: its grants. A **Fence** cuts an epoch off. Central and\n" +
			"every cell serve this group. Some of its kinds only a cell has, which each kind says.",
		kinds: []string{"MachineInstance", "VolumeAttachment", "NetworkAttachment", "Fence", "Host", "HostAllocation",
			"HostProviderStatus", "CellConfiguration", "CellIdentity", "RevokedHostCredential"},
	},
}

const kubernetesAPI = "https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.33/#"

// externalTypes are the types of Kubernetes that the API uses, as Markdown.
var externalTypes = map[string]string{
	"metav1.Condition":     "[Condition](" + kubernetesAPI + "condition-v1-meta)",
	"metav1.Duration":      "duration, such as `30s`",
	"metav1.LabelSelector": "[LabelSelector](" + kubernetesAPI + "labelselector-v1-meta)",
	"metav1.Time":          "[Time](" + kubernetesAPI + "time-v1-meta)",
	"corev1.ResourceList":  "map of resource name to [Quantity](" + kubernetesAPI + "quantity-resource-core)",
	"resource.Quantity":    "[Quantity](" + kubernetesAPI + "quantity-resource-core)",
	"runtime.RawExtension": "object, any fields",
	"types.UID":            "string, a UID",
}

var basicTypes = map[string]string{
	"string": "string", "bool": "boolean", "int": "integer", "int32": "integer", "int64": "integer", "float64": "number", "byte": "integer",
}

// apiPage renders one group.
type apiPage struct {
	*page
	group    apiGroup
	pkg      *goPackage
	prose    prose
	kinds    []string
	sections map[string][]string // the types that follow each kind's spec, status or fields
	users    map[string][]string // per type, links to the fields of it
	// cellOnly and centralOnly are the kinds that only one side serves.
	cellOnly, centralOnly []string
}

// apiPages renders the groups in root/api and their overview.
func apiPages(root string, eri *eriIndex) ([]*page, error) {
	pkgs := map[string]*goPackage{}
	internal := map[string]*goPackage{}
	for _, g := range apiGroups {
		in, err := parseGo(filepath.Join(root, "api", g.name), nil)
		if err != nil {
			return nil, err
		}
		internal[g.name] = in
		if pkgs[g.name], err = parseGo(filepath.Join(root, "api", g.name, "v1alpha1"), map[string]*goPackage{g.name + "api": in}); err != nil {
			return nil, err
		}
	}
	var pages []*page
	index := newPage("api/index.md", "Kubernetes API", "The kinds of ectobase's API groups, by group")
	index.text("ectobase serves four API groups, all in version `v1alpha1`. A field of a `spec` is what somebody asks\n" +
		"for, and a field of a `status` is what a component reports. A field that is not marked **required**\n" +
		"may be left out; in a status, **required** means that the field is always there. Every object also has\n" +
		"the usual `metadata`, an [ObjectMeta](" + kubernetesAPI + "objectmeta-v1-meta), which the pages leave out.")
	for _, g := range apiGroups {
		a := &apiPage{page: newPage("api/"+g.name+".md", title(g.name)+" API", g.description), group: g, pkg: pkgs[g.name],
			cellOnly: internal[g.name].stringList("CellOnlyKinds"), centralOnly: internal[g.name].stringList("CentralOnlyKinds")}
		if err := a.collect(apiGroups, pkgs, eri); err != nil {
			return nil, fmt.Errorf("the group %s: %w", g.name, err)
		}
		if err := a.render(); err != nil {
			return nil, fmt.Errorf("the group %s: %w", g.name, err)
		}
		pages = append(pages, a.page)

		index.heading(2, "["+title(g.name)+"]("+g.name+".md)", g.name)
		index.text("`%s.ectobase.dev/v1alpha1`: %s.", g.name, lowerFirst(g.description))
		var rows [][]string
		for _, k := range a.kinds {
			rows = append(rows, []string{"[" + k + "](" + g.name + ".md#" + strings.ToLower(k) + ")", a.scope(k),
				strings.ReplaceAll(a.prose.line(firstSentence(a.pkg.byName[k].doc)), "](#", "]("+g.name+".md#")})
		}
		index.table([]string{"Kind", "Scope", "What it is"}, rows)
	}
	return append(pages, index), nil
}

// collect finds the group's kinds, the types that each is made of, and what the
// comments' names stand for. groups are the API's, in pkgs.
func (a *apiPage) collect(groups []apiGroup, pkgs map[string]*goPackage, eri *eriIndex) error {
	for _, k := range a.group.kinds {
		if a.pkg.byName[k] == nil {
			return fmt.Errorf("there is no kind %s", k)
		}
	}
	a.kinds = slices.Clone(a.group.kinds)
	for _, t := range a.pkg.types {
		if slices.Contains(t.markers, "+genclient") && !slices.Contains(a.kinds, t.name) {
			a.kinds = append(a.kinds, t.name)
		}
	}
	a.sections, a.users = map[string][]string{}, map[string][]string{}
	seen := map[string]bool{}
	for _, k := range a.kinds {
		seen[k] = true
	}
	for _, k := range a.kinds {
		for _, f := range a.pkg.byName[k].fields {
			if a.isMeta(f) {
				continue
			}
			root := k
			if f.jsonName == "spec" || f.jsonName == "status" {
				root = typeName(f.typ)
				seen[root] = true
			}
			queue := []string{root}
			if root == k {
				queue = localTypes(f.typ)
			}
			for len(queue) > 0 {
				t := a.pkg.byName[queue[0]]
				queue = queue[1:]
				if t == nil || t.name != root && (seen[t.name] || !a.described(t)) {
					continue
				}
				if t.name != root {
					seen[t.name] = true
					a.sections[root] = append(a.sections[root], t.name)
				}
				for _, f := range t.fields {
					queue = append(queue, localTypes(f.typ)...)
				}
			}
		}
	}
	for _, t := range a.pkg.types {
		if !seen[t.name] {
			continue
		}
		for _, f := range t.fields {
			for _, used := range localTypes(f.typ) {
				a.users[used] = append(a.users[used], "["+code(a.label(t.name)+"."+f.jsonName)+"](#"+fieldAnchor(t.name, f.jsonName)+")")
			}
		}
	}

	a.prose = prose{names: map[string]string{}, hidden: map[string]bool{"runtimeapi": true}}
	for _, g := range append(slices.Clone(groups), a.group) { // its own names win
		for _, t := range pkgs[g.name].types {
			for _, f := range t.fields {
				if strings.IndexFunc(f.name[1:], isLower) >= 0 && strings.IndexFunc(f.name[1:], isUpper) >= 0 && f.name != f.jsonName && f.jsonName != "" && pkgs[g.name].byName[f.name] == nil {
					a.prose.names[f.name] = f.jsonName
				}
			}
		}
		for _, f := range pkgs[g.name].funcs {
			a.prose.hidden[f.Name.Name] = true
		}
	}
	kinds := map[string]bool{}
	for _, g := range groups {
		for _, k := range g.kinds {
			kinds[k] = true
		}
	}
	for _, g := range append(slices.Clone(groups), a.group) {
		for _, c := range pkgs[g.name].consts {
			a.prose.names[c.name] = c.value
			// A value of several words is set as code too, unless it is a kind's name.
			if strings.IndexFunc(c.value, isUpper) == 0 && strings.IndexFunc(c.value[1:], isUpper) >= 0 && !kinds[c.value] {
				a.prose.names[c.value] = c.value
			}
		}
	}
	a.prose.link = func(name string) string {
		if seen[name] && !slices.Contains(a.kinds, name) && strings.IndexFunc(name[1:], isUpper) >= 0 {
			return "#" + strings.ToLower(name)
		}
		if eri != nil && strings.Contains(name, ".") {
			if to := eri.find("", name); to != "" {
				return "../eri/" + to
			}
		}
		return ""
	}
	return nil
}

func isUpper(r rune) bool { return r >= 'A' && r <= 'Z' }
func isLower(r rune) bool { return r >= 'a' && r <= 'z' }

// isMeta reports whether f is TypeMeta or ObjectMeta.
func (a *apiPage) isMeta(f goField) bool { return f.inline || f.jsonName == "metadata" }

// label is how the page calls a type: a kind's spec is "Machine.spec".
func (a *apiPage) label(name string) string {
	for _, k := range a.kinds {
		for _, f := range a.pkg.byName[k].fields {
			if (f.jsonName == "spec" || f.jsonName == "status") && typeName(f.typ) == name {
				return k + "." + f.jsonName
			}
		}
	}
	return name
}

// described reports whether t gets a section: a struct, or a set of values with
// comments.
func (a *apiPage) described(t *goType) bool {
	return t.fields != nil || slices.ContainsFunc(a.pkg.consts, func(c *goConst) bool { return c.typ == t.name && c.doc != "" })
}

// localTypes are the types of the package itself in e.
func localTypes(e ast.Expr) []string {
	switch e := e.(type) {
	case *ast.Ident:
		if basicTypes[e.Name] == "" {
			return []string{e.Name}
		}
	case *ast.StarExpr:
		return localTypes(e.X)
	case *ast.ArrayType:
		return localTypes(e.Elt)
	case *ast.MapType:
		return append(localTypes(e.Key), localTypes(e.Value)...)
	}
	return nil
}

func (a *apiPage) scope(kind string) string {
	if slices.Contains(a.pkg.byName[kind].markers, "+genclient:nonNamespaced") {
		return "Cluster"
	}
	return "Namespaced"
}

func (a *apiPage) render() error {
	a.text("`apiVersion: %s.ectobase.dev/v1alpha1`", a.group.name)
	a.text("%s", a.group.intro)
	for _, k := range a.kinds {
		if err := a.kind(k); err != nil {
			return fmt.Errorf("%s: %w", k, err)
		}
	}
	a.constants("Conditions", "Condition", "The types in `status.conditions` of the kinds above.")
	a.constants("Reasons", "Reason", "The reasons of these conditions, by name. The message of a condition has the details.")
	a.constants("Labels", "Label", "")
	a.constants("Annotations", "Annotation", "")
	a.constants("Finalizers", "Finalizer", "")
	return nil
}

func (a *apiPage) kind(name string) error {
	t := a.pkg.byName[name]
	a.heading(2, name, strings.ToLower(name))
	served := ""
	switch {
	case slices.Contains(a.cellOnly, name):
		served = " Only a cell serves it."
	case slices.Contains(a.centralOnly, name):
		served = " Only central serves it."
	case a.group.name == "runtime":
		served = " Central and the cells serve it."
	}
	scope := "Cluster-scoped."
	if a.scope(name) == "Namespaced" {
		scope = "Namespaced."
	}
	a.text("*%s%s*", scope, served)
	a.lines(a.prose.markdown(t.doc))
	if example, err := examples.ReadFile("examples/" + strings.ToLower(name) + ".yaml"); err == nil {
		a.text("```yaml\n%s\n```", strings.TrimSpace(string(example)))
	}
	var own []goField
	for _, f := range t.fields {
		if a.isMeta(f) {
			continue
		}
		if f.jsonName != "spec" && f.jsonName != "status" {
			own = append(own, f)
			continue
		}
		root := a.pkg.byName[typeName(f.typ)]
		a.heading(3, name+" "+f.jsonName, strings.ToLower(root.name))
		if err := a.fields(root); err != nil {
			return err
		}
		if err := a.types(a.sections[root.name]); err != nil {
			return err
		}
	}
	if len(own) > 0 {
		a.heading(3, name+" fields", strings.ToLower(name)+"-fields")
		if err := a.fields(&goType{name: name, fields: own}); err != nil {
			return err
		}
		return a.types(a.sections[name])
	}
	return nil
}

func (a *apiPage) types(names []string) error {
	for _, name := range names {
		t := a.pkg.byName[name]
		a.heading(3, name, strings.ToLower(name))
		if users := a.users[name]; len(users) > 0 {
			a.text("*In %s*", strings.Join(users, ", "))
		}
		if t.fields != nil {
			if err := a.fields(t); err != nil {
				return err
			}
			continue
		}
		a.lines(a.about(name).markdown(t.doc))
		var list []entry
		for _, c := range a.pkg.consts {
			if c.typ == name {
				list = append(list, entry{name: c.value, anchor: fieldAnchor(name, c.value), body: a.prose.markdown(lead(c.doc, c.name, c.value))})
			}
		}
		a.entries(list)
	}
	return nil
}

// fields adds a struct's comment and fields.
func (a *apiPage) fields(t *goType) error {
	doc := t.doc
	if label := a.label(t.name); label != t.name {
		if rest, ok := strings.CutPrefix(doc, t.name+" "); ok {
			doc = "The " + label[strings.Index(label, ".")+1:] + " " + rest
		}
	}
	a.lines(a.about(t.name).markdown(doc))
	var list []entry
	for _, f := range t.fields {
		if f.jsonName == "" {
			return fmt.Errorf("%s.%s has no JSON name", t.name, f.name)
		}
		typ, err := a.typ(f.typ)
		if err != nil {
			return fmt.Errorf("%s.%s: %w", t.name, f.name, err)
		}
		e := entry{name: f.jsonName, anchor: fieldAnchor(t.name, f.jsonName), facts: []string{typ}, body: a.prose.markdown(lead(f.doc, f.name, f.jsonName))}
		if !f.optional {
			e.facts = append(e.facts, "**required**")
		}
		for _, m := range f.markers {
			if d, ok := strings.CutPrefix(m, "+kubebuilder:default="); ok {
				e.facts = append(e.facts, "default "+code(d))
			}
			if key, ok := strings.CutPrefix(m, "+listMapKey="); ok {
				e.facts = append(e.facts, "one per "+code(key))
			}
		}
		if values := a.values(f.typ); values != "" {
			if len(e.body) > 0 {
				e.body = append(e.body, "")
			}
			e.body = append(e.body, values)
		}
		list = append(list, e)
	}
	a.entries(list)
	return nil
}

// about is the prose of the section on name.
func (a *apiPage) about(name string) prose {
	p := a.prose
	p.self = name
	return p
}

// values lists what a field of a set of values without comments may be.
func (a *apiPage) values(e ast.Expr) string {
	for _, name := range localTypes(e) {
		t := a.pkg.byName[name]
		if t == nil || a.described(t) {
			continue
		}
		var values []string
		for _, c := range a.pkg.consts {
			if c.typ == name {
				values = append(values, code(c.value))
			}
		}
		switch len(values) {
		case 0:
		case 1:
			return "Its only value is " + values[0] + "."
		default:
			return "One of " + strings.Join(values, ", ") + "."
		}
	}
	return ""
}

func (a *apiPage) typ(e ast.Expr) (string, error) {
	switch e := e.(type) {
	case *ast.Ident:
		if b := basicTypes[e.Name]; b != "" {
			return b, nil
		}
		t := a.pkg.byName[e.Name]
		switch {
		case t == nil:
			return "", fmt.Errorf("unknown type %s", e.Name)
		case a.described(t):
			return "[" + t.name + "](#" + strings.ToLower(t.name) + ")", nil
		case basicTypes[t.alias] != "":
			return basicTypes[t.alias], nil
		}
		return "", fmt.Errorf("the type %s is neither a struct nor a string or number", e.Name)
	case *ast.StarExpr:
		return a.typ(e.X)
	case *ast.ArrayType:
		if typeName(e.Elt) == "byte" {
			return "bytes, in base64", nil
		}
		elt, err := a.typ(e.Elt)
		return "list of " + elt, err
	case *ast.MapType:
		key, err := a.typ(e.Key)
		if err != nil {
			return "", err
		}
		value, err := a.typ(e.Value)
		return "map of " + key + " to " + value, err
	case *ast.SelectorExpr:
		if t := externalTypes[typeName(e)]; t != "" {
			return t, nil
		}
	}
	return "", fmt.Errorf("unknown type %s: add it to externalTypes", typeName(e))
}

// constants adds a section with the untyped constants whose names begin with
// prefix. Reasons are sorted, as a reader looks them up.
func (a *apiPage) constants(heading, prefix, intro string) {
	var list []entry
	var bare []string
	at := map[*goConst]int{}
	times := map[string]int{} // a value may have a constant per kind
	for _, c := range a.pkg.consts {
		if c.typ != "" || !strings.HasPrefix(c.name, prefix) {
			continue
		}
		anchor := strings.ToLower(prefix) + "-" + slug(c.value)
		if times[anchor]++; times[anchor] > 1 {
			anchor += fmt.Sprintf("-%d", times[anchor])
		}
		e := entry{name: c.value, anchor: anchor, body: a.prose.markdown(lead(c.doc, c.name, c.value))}
		i, shared := at[c.with]
		switch {
		case c.with != nil && shared:
			list[i].more = append(list[i].more, e)
		case len(e.body) == 0:
			bare = append(bare, code(c.value))
		default:
			at[c] = len(list)
			list = append(list, e)
		}
	}
	if len(list)+len(bare) == 0 {
		return
	}
	if prefix == "Reason" {
		slices.SortStableFunc(list, func(x, y entry) int { return strings.Compare(x.name, y.name) })
		slices.Sort(bare)
	}
	a.heading(2, heading, strings.ToLower(heading))
	if intro != "" {
		a.text("%s", intro)
	}
	a.entries(list)
	if len(bare) > 0 {
		a.text("Without a description: %s.", strings.Join(bare, ", "))
	}
}

func fieldAnchor(typ, field string) string { return strings.ToLower(typ + "-" + field) }

// slug makes an anchor of a value such as a label's name.
func slug(s string) string {
	return strings.Trim(strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return '-'
	}, strings.ToLower(s)), "-")
}

func title(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}

// firstSentence is the first sentence of a comment.
func firstSentence(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if i := strings.Index(s, ". "); i >= 0 {
		return s[:i+1]
	}
	return s
}
