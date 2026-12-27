// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// prose turns source comments into Markdown. It sets identifiers as code, links
// the names that link resolves, and drops references to design notes that a
// reader of the site does not have.
type prose struct {
	// names maps an identifier of the source to what a user sees of it, such as
	// a Go constant to its value.
	names map[string]string
	// link returns where a name is described, "" if nowhere. It may be nil.
	link func(name string) string
	// hidden are names that say nothing to a user, such as those of Go functions.
	// A parenthesis with one of them alone goes.
	hidden map[string]bool
	// self is what the text is about. It stays plain.
	self string
}

// block is a paragraph, a list item or a line of preformatted text.
type block struct {
	kind blockKind
	// marker is a list item's: "-", "1." or, for "key: text", the key.
	marker string
	text   string
}

type blockKind int

const (
	paragraph blockKind = iota
	item
	keyed
	preformatted
)

var (
	itemLine = regexp.MustCompile(`^\s*(-|\d+\.)\s+(.*)$`)
	// keyLine is an indented "key: text", as a comment lists well-known keys.
	keyLine = regexp.MustCompile(`^\s{2,}([\w.-]+/[\w.-]+): (.*)$`)
)

// parseBlocks splits a comment into its blocks.
func parseBlocks(comment string) []block {
	var blocks []block
	open := false // the last block takes a continuation line
	for line := range strings.Lines(strings.TrimSpace(comment) + "\n") {
		line = strings.TrimRight(line, " \t\n")
		text := strings.TrimSpace(line)
		indented := text != "" && line != text
		last := len(blocks) - 1
		inList := open && (blocks[last].kind == item || blocks[last].kind == keyed)
		if m := itemLine.FindStringSubmatch(line); m != nil && (indented || !open || inList) {
			blocks, open = append(blocks, block{item, m[1], m[2]}), true
			continue
		}
		if m := keyLine.FindStringSubmatch(line); m != nil {
			blocks, open = append(blocks, block{keyed, m[1], m[2]}), true
			continue
		}
		switch {
		case text == "":
			open = false
		case indented && inList, open && !indented && !inList && blocks[last].kind == paragraph:
			blocks[last].text += " " + text
		case indented:
			blocks, open = append(blocks, block{kind: preformatted, text: strings.TrimPrefix(line, "  ")}), true
		default:
			blocks, open = append(blocks, block{kind: paragraph, text: text}), true
		}
	}
	return blocks
}

// markdown renders a comment as lines of Markdown.
func (p prose) markdown(comment string) []string {
	var lines []string
	blocks := parseBlocks(comment)
	for i, b := range blocks {
		if i > 0 && (b.kind == paragraph || b.kind != blocks[i-1].kind) {
			lines = append(lines, "")
		}
		switch b.kind {
		case paragraph:
			lines = append(lines, p.paragraph(b.text, len(blocks) > 1))
		case item:
			marker := b.marker
			lines = append(lines, marker+strings.Repeat(" ", 4-len(marker))+p.inline(b.text))
		case keyed:
			lines = append(lines, "-   "+code(b.marker)+": "+p.inline(b.text))
		case preformatted:
			if i == 0 || blocks[i-1].kind != preformatted {
				lines = append(lines, "```text")
			}
			lines = append(lines, strings.TrimPrefix(b.text, "\t"))
			if i == len(blocks)-1 || blocks[i+1].kind != preformatted {
				lines = append(lines, "```")
			}
		}
	}
	return lines
}

// line renders a comment as one line, for a cell of a table.
func (p prose) line(comment string) string {
	return strings.ReplaceAll(p.inline(strings.Join(strings.Fields(comment), " ")), "|", "&#124;")
}

// runIn is the short title that a long comment starts a paragraph with, as in
// "Credentials. A backend never logs them."
var runIn = regexp.MustCompile(`^((?:[A-Z][a-z'-]*)(?:,? [\w'-]+){0,5})\. (.*)$`)

// sentence matches what looks like such a title and is a sentence.
var sentence = regexp.MustCompile(`^(It|They|This|That|There|Nothing|None|No|Nobody|Everything|OK|Without|A|An|The)\b`)

func (p prose) paragraph(text string, long bool) string {
	if m := runIn.FindStringSubmatch(text); long && m != nil && (!sentence.MatchString(m[1]) || strings.HasPrefix(m[1], "A prepared ")) {
		return "**" + p.inline(m[1]) + ".** " + p.inline(m[2])
	}
	return p.inline(text)
}

var (
	parenthesis = regexp.MustCompile(`\s*\(([^()]*)\)`)
	// note is a reference to a spec, a design or a plan, such as "cell-controllers
	// spec §3.4, §12" or "plan A D-A15".
	note = regexp.MustCompile(`^(?:(?:ERI |[Cc]ell-controllers |[Cc]ell-apiserver |migration |[Cc]ell allocation and fencing )?(?:spec|design|plan [AB]|M5 contracts|user decisions)|\[af\])?,? ?` +
		`(?:§[\d.]*\d(?: item \d+)?|D-[A-Z]\d+|[A-Z]{1,2}\d+|B-create|[\d.]+\d|\d{4}-\d\d-\d\d)$`)
	history = regexp.MustCompile(`^(added for provider readiness|additive)$`)
)

// dropNotes removes the references to design notes in parentheses. What else
// stands there stays.
func (p prose) dropNotes(text string) string {
	return parenthesis.ReplaceAllStringFunc(text, func(m string) string {
		inner := parenthesis.FindStringSubmatch(m)[1]
		var kept []string
		dropped := false
		for part := range strings.SplitSeq(inner, ";") {
			part = strings.TrimSpace(part)
			head, rest, colon := strings.Cut(part, ": ")
			if isNotes(head) || p.hidden[strings.TrimPrefix(part, "see ")] {
				dropped = true
				if colon && isNotes(head) {
					kept = append(kept, rest)
				}
				continue
			}
			for i := strings.LastIndex(part, ", "); i >= 0 && isNotes(part[i+2:]); i = strings.LastIndex(part, ", ") {
				part, dropped = part[:i], true
			}
			kept = append(kept, part)
		}
		switch {
		case !dropped:
			return m
		case len(kept) == 0:
			return ""
		}
		return " (" + strings.Join(kept, "; ") + ")"
	})
}

func isNotes(s string) bool {
	s = strings.Join(strings.Fields(s), " ")
	for part := range strings.SplitSeq(s, ", ") {
		if !note.MatchString(part) && !history.MatchString(part) {
			return false
		}
	}
	return true
}

// word matches what inline looks at: code that is marked already, quoted words, the
// states of conditions, addresses, flags, names with placeholders, paths, names of
// the API's domains and identifiers.
var word = regexp.MustCompile("`[^`]+`" +
	`|"[^"\s]*"` +
	`|[A-Z]\w+=(?:True|False|Unknown)(?:/\w+)?` +
	`|https?://[^\s,;)]*[^\s,;).]` +
	`|\$?\b[A-Z][A-Z0-9]*(?:_[A-Z0-9]+)+\b` +
	`|\b(?:tls|ca)\.(?:crt|key)\b` +
	`|--[a-z][a-z0-9-]*[a-z0-9](?:=[\w./:-]*\w)?` +
	`|(?:[\w./:@-]*<\w[\w ,-]*>)+(?:[\w./:@-]*\w)?` +
	`|\b(?:docs|hack|pkg|eri|deploy)/[\w./-]*\w` +
	`|(?:[a-z0-9-]+\.)*ectobase\.dev(?:/(?:[\w.-]*\w)?)?` +
	`|[A-Za-z_]\w*(?:\.[A-Za-z_]\w*|\[\w*\])*`)

var (
	camel     = regexp.MustCompile(`^[a-z][a-z0-9]*[A-Z]\w*([.\[].*)?$|^[a-z]\w*(\.\w+)*\.[a-zA-Z]+[A-Z]\w*$|\]`)
	state     = regexp.MustCompile(`=(True|False|Unknown)`)
	filePath  = regexp.MustCompile(`^(docs|hack|pkg|eri|deploy)/|^(tls|ca)\.(crt|key)$`)
	fieldPath = regexp.MustCompile(`^(spec|status|metadata)\.`)
	// ordinary are words that only look like identifiers.
	ordinary = map[string]bool{"gRPC": true, "mTLS": true, "eBPF": true, "iSCSI": true, "vCPU": true, "vCPUs": true}
)

// inline renders one run of text.
func (p prose) inline(text string) string {
	text = p.dropNotes(text)
	var b strings.Builder
	end := 0
	for _, at := range word.FindAllStringIndex(text, -1) {
		b.WriteString(escape(text[end:at[0]]))
		b.WriteString(p.word(text[at[0]:at[1]]))
		end = at[1]
	}
	b.WriteString(escape(text[end:]))
	return twice.ReplaceAllStringFunc(quoted.ReplaceAllString(b.String(), "$1"), func(m string) string {
		if s := twice.FindStringSubmatch(m); s[1] == s[2] {
			return code(s[1])
		}
		return m
	})
}

// quoted is code in quotes, which it does not need.
var quoted = regexp.MustCompile("\"(`[^`]+`)\"")

// twice is a name with its own value in parentheses, once names showed the value.
var twice = regexp.MustCompile("`?([a-zA-Z0-9_./-]+)`? [(]`([^`]+)`[)]")

func (p prose) word(w string) string {
	if w == `""` {
		return code(w)
	}
	if strings.HasPrefix(w, "`") || strings.HasPrefix(w, `"`) {
		return code(w[1 : len(w)-1])
	}
	if w == p.self {
		return escape(w)
	}
	if strings.HasPrefix(w, "http") && strings.Contains(w, "://") {
		return "<" + w + ">"
	}
	if p.link != nil {
		if to := p.link(w); to != "" {
			return "[" + code(w) + "](" + to + ")"
		}
	}
	if shown, ok := p.names[w]; ok {
		return code(shown)
	}
	switch {
	case ordinary[w]:
	case strings.HasPrefix(w, "--"), strings.ContainsAny(w, "<_"), strings.Contains(w, "ectobase.dev"),
		fieldPath.MatchString(w), filePath.MatchString(w), camel.MatchString(w), state.MatchString(w):
		return code(w)
	}
	return escape(w)
}

var escaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "{", "&#123;", "}", "&#125;",
	"*", `\*`, "_", `\_`, "[", `\[`, "]", `\]`, "`", "\\`", "~", "&#126;", "^", "&#94;", "==", "&#61;&#61;", `\`, `\\`)

// escape keeps Markdown, its extensions and Jinja from reading s as theirs.
func escape(s string) string { return escaper.Replace(s) }

// code sets s as inline code. What a table or Jinja would misread within
// backticks becomes HTML.
func code(s string) string {
	if strings.ContainsAny(s, "`|") || strings.Contains(s, "{{") || strings.Contains(s, "{%") {
		r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "|", "&#124;", "{", "&#123;", "}", "&#125;", "`", "&#96;")
		return "<code>" + r.Replace(s) + "</code>"
	}
	return "`" + s + "`"
}

// condition is the status in parentheses that a reason's comment may begin with,
// as in "ReasonRejected (HostScheduled False): ...".
var condition = regexp.MustCompile(`^\s\(([^()]*)\):\s`)

// status is a condition with its status, as such a comment has it.
var status = regexp.MustCompile(`(\w+) (True|False|Unknown)\b`)

// lead rewrites the start of a comment that names what it describes. "Name: text"
// loses the name, and "Name does" gets shown in its place as code.
func lead(comment, name, shown string) string {
	rest, ok := strings.CutPrefix(comment, name)
	if !ok {
		return comment
	}
	if m := condition.FindStringSubmatch(rest); m != nil {
		states := status.ReplaceAllString(m[1], "`$1=$2`")
		if status := strings.TrimSpace(m[1]); status == "True" || status == "False" || status == "Unknown" {
			states = "`" + status + "`"
		}
		return states + ": " + strings.TrimPrefix(rest, m[0])
	}
	if after, ok := strings.CutPrefix(rest, ":"); ok {
		return capitalize(strings.TrimSpace(after))
	}
	if rest == "" || rest[0] == ' ' || rest[0] == ',' || rest[0] == '\n' {
		return "`" + shown + "`" + rest
	}
	return comment
}

// capitalize starts s with a capital, unless it starts with an identifier.
func capitalize(s string) string {
	if s == "" {
		return s
	}
	first := word.FindString(s)
	if strings.ContainsAny(first, "._`<-/\"") || camel.MatchString(first) || !strings.HasPrefix(s, first) {
		return s
	}
	r, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(r)) + s[n:]
}
