// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"go/ast"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
)

// eriPage is the page of one file of the ERI.
type eriPage struct {
	// pkg is the part of the protobuf package's name that is the file's own.
	pkg         string
	file        string
	title       string
	description string
	about       string // for the overview
}

// The pages, in the order of the overview. Every file has one.
var eriPages = []eriPage{
	{"identity", "identity", "Identity", "What an endpoint is, what it supports and whether it is ready", "Every endpoint, next to its other services."},
	{"machine", "machine-runtime", "MachineRuntime", "Runs virtual machines on a host", "A hypervisor provider, on each host."},
	{"volumeruntime", "volume-runtime", "VolumeRuntime", "Manages volumes on a storage backend, and fences there", "A storage provider, next to its backend."},
	{"volumeplugin", "volume-plugin", "VolumePlugin", "Makes a published volume a device of a host", "A storage provider, on each host."},
	{"networkruntime", "network-runtime", "NetworkRuntime", "Makes network attachments reachable at the backend, and fences there", "A network provider, next to its backend."},
	{"networkplugin", "network-plugin", "NetworkPlugin", "Makes a network attachment a device of a host", "A network provider, on each host."},
	{"kms", "key-management", "KeyManagement", "Wraps and unwraps the keys of encrypted volumes (a draft)", "Nobody yet: it is a draft."},
	{"core", "core", "Shared messages", "The messages that several ERI services use, and the rules of delegation", ""},
}

// eriIndex knows where the pages describe each message, method and field.
type eriIndex struct {
	at    map[string]string // "<pkg>.<name>" to "<file>.md#<anchor>"
	files map[string]protoreflect.FileDescriptor
	// reasons are those of the errors.
	reasons []string
}

// readERI reads the descriptors that buf build --as-file-descriptor-set wrote.
func readERI(file string) (*eriIndex, error) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	set := &descriptorpb.FileDescriptorSet{}
	if err := proto.Unmarshal(raw, set); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	files, err := protodesc.NewFiles(set)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	x := &eriIndex{at: map[string]string{}, files: map[string]protoreflect.FileDescriptor{}}
	files.RangeFiles(func(f protoreflect.FileDescriptor) bool {
		if p := string(f.Package()); strings.HasPrefix(p, "ectobase.eri.") {
			x.files[pkgOf(f)] = f
		}
		return true
	})
	for pkg, f := range x.files {
		i := slices.IndexFunc(eriPages, func(p eriPage) bool { return p.pkg == pkg })
		if i < 0 {
			return nil, fmt.Errorf("%s has no page: add it to eriPages", f.Path())
		}
		add := func(name, anchor string) { x.at[pkg+"."+name] = eriPages[i].file + ".md#" + anchor }
		for s := range each(f.Services()) {
			x.at[pkg+"."+string(s.Name())] = eriPages[i].file + ".md"
			for m := range each(s.Methods()) {
				add(string(s.Name())+"."+string(m.Name()), anchorOf(m))
				add(string(m.Name()), anchorOf(m))
			}
		}
		for m := range each(f.Messages()) {
			add(string(m.Name()), anchorOf(m))
			for fd := range each(m.Fields()) {
				add(string(m.Name())+"."+string(fd.Name()), anchorOf(fd))
			}
		}
		for e := range each(f.Enums()) {
			add(string(e.Name()), anchorOf(e))
		}
	}
	return x, nil
}

func pkgOf(d protoreflect.Descriptor) string {
	return strings.Split(string(d.ParentFile().Package()), ".")[2]
}

func anchorOf(d protoreflect.Descriptor) string {
	if f, ok := d.(protoreflect.FieldDescriptor); ok {
		return fieldAnchor(string(f.Parent().Name()), string(f.Name()))
	}
	return strings.ToLower(string(d.Name()))
}

// each ranges over one of protoreflect's lists.
func each[D any](list interface {
	Len() int
	Get(int) D
}) func(func(D) bool) {
	return func(yield func(D) bool) {
		for i := range list.Len() {
			if !yield(list.Get(i)) {
				return
			}
		}
	}
}

// find returns where name is described: "<file>.md#<anchor>", "" if nowhere. A
// name may begin with its package or service, else it is of pkg or a service's.
func (x *eriIndex) find(pkg, name string) string {
	name = strings.TrimPrefix(name, "ectobase.eri.")
	if head, rest, ok := strings.Cut(name, "."); ok {
		if x.files[head] != nil && rest == "proto" {
			for _, p := range eriPages {
				if p.pkg == head {
					return p.file + ".md"
				}
			}
		}
		if x.files[head] != nil {
			return x.at[head+"."+strings.TrimPrefix(rest, "v1alpha1.")]
		}
		for p, f := range x.files {
			if f.Services().ByName(protoreflect.Name(head)) != nil {
				if to := x.at[p+"."+rest]; to != "" {
					return to
				}
			}
		}
	}
	if to := x.at[pkg+"."+name]; to != "" {
		return to
	}
	if to := x.at["core."+name]; to != "" || !strings.Contains(name, ".") {
		return to
	}
	found := ""
	for p := range x.files {
		if to := x.at[p+"."+name]; to != "" {
			if found != "" {
				return "" // two packages have one
			}
			found = to
		}
	}
	return found
}

// pages renders the ERI. errors is the directory of the package that has the
// reasons of its errors.
func (x *eriIndex) pages(errors string) ([]*page, error) {
	pkg, err := parseGo(errors, nil)
	if err != nil {
		return nil, err
	}
	for _, c := range pkg.consts {
		if strings.HasPrefix(c.name, "Reason") {
			x.reasons = append(x.reasons, c.value)
		}
	}
	index := newPage("eri/index.md", "ERI", "The gRPC contract between ectobase and the providers of machines, volumes and networks")
	index.text("The Ectobase Runtime Interface (ERI) is what a provider implements: gRPC services that ectobase calls\n" +
		"on each host and at each backend. Its version is `v1alpha1`. The protobuf files are in\n" +
		"[`eri/proto`](" + source + "eri/proto), and the Go module `github.com/ectobase/ectobase/eri` has the\n" +
		"generated code, a fake of every service and a conformance suite.")
	index.text("A provider for machines implements MachineRuntime. One for volumes or networks has two parts: a\n" +
		"runtime at the backend, which also fences, and a plugin on each host, which never does. Every endpoint\n" +
		"serves Identity.")
	var rows [][]string
	var pages []*page
	for _, p := range eriPages {
		f := x.files[p.pkg]
		if f == nil {
			return nil, fmt.Errorf("the descriptors have no package %s", p.pkg)
		}
		pages = append(pages, x.page(p, f))
		if p.about != "" {
			rows = append(rows, []string{"[" + p.title + "](" + p.file + ".md)", p.description + ".", p.about})
		}
	}
	index.table([]string{"Service", "What it does", "Who implements it"}, rows)
	index.text("[Shared messages](core.md) are used by several services. It also has the rules of a delegation, which\n" +
		"every backend keeps. [Error reasons](errors.md) lists how a refusal is told.")
	index.text("The fields are those of proto3: one that is left out has the zero value of its type, such as an empty\n" +
		"string or 0. Of the fields that name the same **oneof**, a message has at most one.")
	return append(pages, index, x.errorsPage(pkg)), nil
}

func (x *eriIndex) prose(pkg string) prose {
	file := ""
	for _, p := range eriPages {
		if p.pkg == pkg {
			file = p.file + ".md"
		}
	}
	return prose{link: func(name string) string {
		// A single word such as Fence or Volume is mostly just that.
		if !strings.Contains(name, ".") && (strings.IndexFunc(name[1:], isUpper) < 0 || x.isMethod(pkg, name)) {
			return ""
		}
		to := x.find(pkg, name)
		if rest, ok := strings.CutPrefix(to, file); ok && strings.HasPrefix(rest, "#") {
			return rest
		}
		return to
	}, names: x.words(pkg)}
}

func (x *eriIndex) isMethod(pkg, name string) bool {
	_, ok := x.methods(pkg)[name]
	return ok
}

// methods are the names of a package's methods that are no plain words.
func (x *eriIndex) methods(pkg string) map[string]string {
	names := map[string]string{}
	if f := x.files[pkg]; f != nil {
		for s := range each(f.Services()) {
			for m := range each(s.Methods()) {
				if n := string(m.Name()); strings.IndexFunc(n[1:], isUpper) >= 0 {
					names[n] = n
				}
			}
		}
	}
	return names
}

// codes are the gRPC codes that comments name.
var codes = []string{"FailedPrecondition", "InvalidArgument", "NotFound", "AlreadyExists", "ResourceExhausted", "Unavailable", "Unimplemented"}

// words are what comments write in capitals: a gRPC code, an error's reason, or an
// enum's value without its prefix.
func (x *eriIndex) words(pkg string) map[string]string {
	names := x.methods(pkg)
	for _, c := range codes {
		names[c] = c
	}
	for _, r := range x.reasons {
		names[r] = r
	}
	for _, f := range x.files {
		for e := range each(f.Enums()) {
			for v := range each(e.Values()) {
				if w := strings.TrimPrefix(string(v.Name()), enumPrefix(e)); len(w) > 4 {
					names[w] = w
				}
			}
		}
	}
	return names
}

// enumPrefix is what every value of an enum begins with.
func enumPrefix(e protoreflect.EnumDescriptor) string {
	return strings.TrimSuffix(string(e.Values().Get(0).Name()), "UNSPECIFIED")
}

func (x *eriIndex) page(e eriPage, f protoreflect.FileDescriptor) *page {
	w := &eriWriter{page: newPage("eri/"+e.file+".md", e.title, e.description), index: x, prose: x.prose(e.pkg), pkg: e.pkg}
	w.text("Package `%s`, in [`%s`](%seri/proto/%s).", f.Package(), path.Base(f.Path()), source, f.Path())
	w.lines(w.prose.markdown(w.preamble(f)))
	done := map[protoreflect.FullName]bool{}
	for s := range each(f.Services()) {
		w.lines(w.about(s).markdown(commentOf(s)))
		for m := range each(s.Methods()) {
			w.heading(2, string(m.Name()), anchorOf(m))
			w.lines(w.about(m).markdown(commentOf(m)))
			for _, part := range []struct {
				label  string
				msg    protoreflect.MessageDescriptor
				stream bool
			}{{"Request", m.Input(), m.IsStreamingClient()}, {"Response", m.Output(), m.IsStreamingServer()}} {
				if part.stream {
					part.label += " stream"
				}
				if done[part.msg.FullName()] {
					w.text("**%s:** %s", part.label, w.typeLink(part.msg))
					continue
				}
				done[part.msg.FullName()] = true
				empty := ""
				if part.msg.Fields().Len() == 0 {
					empty = ", without fields"
				}
				w.text("**%s:** `%s`{ #%s }%s", part.label, part.msg.Name(), anchorOf(part.msg), empty)
				w.message(part.msg)
			}
		}
	}
	level := 2
	var messages []protoreflect.MessageDescriptor
	for m := range each(f.Messages()) {
		if !done[m.FullName()] {
			messages = append(messages, m)
		}
	}
	if f.Services().Len() > 0 {
		level = 3
		if len(messages) > 0 {
			w.heading(2, "Messages", "messages")
		}
	}
	for _, m := range messages {
		w.heading(level, string(m.Name()), anchorOf(m))
		w.message(m)
	}
	if level == 3 && f.Enums().Len() > 0 {
		w.heading(2, "Enums", "enums")
	}
	for e := range each(f.Enums()) {
		w.heading(level, string(e.Name()), anchorOf(e))
		w.lines(w.about(e).markdown(commentOf(e)))
		var list []entry
		for v := range each(e.Values()) {
			name := string(v.Name())
			doc := lead(commentOf(v), name, name)
			// Some comments name a value without its enum's prefix.
			if head, _, ok := strings.Cut(doc, ":"); ok && strings.HasSuffix(name, "_"+head) {
				doc = lead(doc, head, name)
			}
			list = append(list, entry{name: name, facts: []string{fmt.Sprintf("= %d", v.Number())}, body: w.prose.markdown(doc)})
		}
		w.entries(list)
	}
	return w.page
}

type eriWriter struct {
	*page
	index *eriIndex
	prose prose
	pkg   string
}

// preamble is what a file says before its first declaration.
func (w *eriWriter) preamble(f protoreflect.FileDescriptor) string {
	var first protoreflect.Descriptor
	switch {
	case f.Services().Len() > 0:
		first = f.Services().Get(0)
	case f.Enums().Len() > 0:
		first = f.Enums().Get(0)
	default:
		return ""
	}
	var parts []string
	for _, c := range f.SourceLocations().ByDescriptor(first).LeadingDetachedComments {
		parts = append(parts, uncomment(c))
	}
	return strings.Join(parts, "\n\n")
}

func commentOf(d protoreflect.Descriptor) string {
	return uncomment(d.ParentFile().SourceLocations().ByDescriptor(d).LeadingComments)
}

// uncomment removes the space that follows each line's //.
func uncomment(s string) string {
	var b strings.Builder
	for line := range strings.Lines(s) {
		b.WriteString(strings.TrimPrefix(line, " "))
	}
	return strings.TrimSpace(b.String())
}

// about is the prose of the section on d.
func (w *eriWriter) about(d protoreflect.Descriptor) prose {
	p := w.prose
	p.self = string(d.Name())
	return p
}

func (w *eriWriter) message(m protoreflect.MessageDescriptor) {
	doc := commentOf(m)
	if !strings.HasPrefix(doc, string(m.Name())+" ") {
		doc = lead(doc, string(m.Name()), "")
	}
	w.lines(w.about(m).markdown(doc))
	var list []entry
	for f := range each(m.Fields()) {
		e := entry{name: string(f.Name()), anchor: anchorOf(f), facts: []string{w.fieldType(f)},
			body: w.prose.markdown(lead(commentOf(f), string(f.Name()), string(f.Name())))}
		if o := f.ContainingOneof(); o != nil && !o.IsSynthetic() {
			e.facts = append(e.facts, "oneof "+code(string(o.Name())))
		}
		if o, ok := f.Options().(*descriptorpb.FieldOptions); ok && o.GetDebugRedact() {
			e.facts = append(e.facts, "secret (`debug_redact`)")
		}
		list = append(list, e)
	}
	w.entries(list)
}

func (w *eriWriter) fieldType(f protoreflect.FieldDescriptor) string {
	switch {
	case f.IsMap():
		return "map of " + w.fieldType(f.MapKey()) + " to " + w.fieldType(f.MapValue())
	case f.IsList():
		return "list of " + w.elementType(f)
	}
	return w.elementType(f)
}

func (w *eriWriter) elementType(f protoreflect.FieldDescriptor) string {
	switch {
	case f.Message() != nil:
		return w.typeLink(f.Message())
	case f.Enum() != nil:
		return w.typeLink(f.Enum())
	}
	return f.Kind().String()
}

func (w *eriWriter) typeLink(d protoreflect.Descriptor) string {
	to := w.index.at[pkgOf(d)+"."+string(d.Name())]
	if pkgOf(d) == w.pkg {
		to = to[strings.Index(to, "#"):]
	}
	return "[" + string(d.Name()) + "](" + to + ")"
}

// eachCode is the code that a comment gives its reasons.
var eachCode = regexp.MustCompile(`(?:with\s+code|Its\s+code\s+is)\s+(\w+)`)

// errorsPage lists the reasons of the ERI's errors, from the constants of the
// package that makes them. The functions there say each one's code.
func (x *eriIndex) errorsPage(pkg *goPackage) *page {
	codes, docs := map[string]string{}, map[string]string{}
	for _, f := range pkg.funcs {
		if f.Body == nil {
			continue
		}
		ast.Inspect(f.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) < 2 {
				return true
			}
			if c, ok := strings.CutPrefix(typeName(call.Args[0]), "codes."); ok {
				reason := typeName(call.Args[1])
				doc, _ := comment(f.Doc)
				codes[reason], docs[reason] = c, capitalize(strings.TrimSpace(strings.TrimPrefix(doc, f.Name.Name)))
			}
			return true
		})
	}
	p := newPage("eri/errors.md", "Error reasons", "How an ERI service tells why it refuses a call")
	p.text("An error of the ERI is a gRPC status with a `google.rpc.ErrorInfo` whose domain is `eri.ectobase.dev`.\n" +
		"Callers go by its **reason**, never by the text. The Go package\n" +
		"[`eristatus`](" + source + "eri/eristatus) makes and reads them.")
	pr := x.prose("")
	for _, c := range pkg.consts {
		pr.names[c.name] = c.value
	}
	var list []entry
	at := map[*goConst]int{}
	for _, c := range pkg.consts {
		if !strings.HasPrefix(c.name, "Reason") {
			continue
		}
		e := entry{name: c.value, anchor: strings.ToLower(c.value)}
		doc := lead(c.doc, c.name, c.value)
		if docs[c.name] != "" && !strings.HasPrefix(c.doc, c.name) {
			doc = docs[c.name]
		}
		shared := c.with
		if shared == nil {
			shared = c
		}
		if m := eachCode.FindStringSubmatch(shared.doc); m != nil && codes[c.name] == "" {
			codes[c.name] = m[1]
		}
		if codes[c.name] != "" {
			e.facts = []string{"code " + code(codes[c.name])}
		}
		if own := paragraphOf(shared.doc, c.value); own != "" {
			doc = capitalize(own)
		} else if i, ok := at[c.with]; ok && docs[c.name] == "" {
			list[i].more = append(list[i].more, e)
			continue
		}
		e.body = pr.markdown(doc)
		at[c] = len(list)
		list = append(list, e)
	}
	p.entries(list)
	return p
}

// paragraphOf returns what a comment for several constants says of the one with
// this value: the lines from "VALUE: " to the next such start.
func paragraphOf(doc, value string) string {
	var own []string
	in := false
	text := strings.ReplaceAll(doc, ". ", ".\n")
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		if head, rest, ok := strings.Cut(line, ": "); ok && head == strings.ToUpper(head) && !strings.Contains(head, " ") {
			in = head == value
			line = rest
		}
		if in {
			own = append(own, line)
		}
	}
	return strings.Join(own, " ")
}
