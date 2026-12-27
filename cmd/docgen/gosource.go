// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

// goPackage is what the pages need of a package's source: its types and its
// string constants, with their comments, in the order of the files' names.
type goPackage struct {
	types  []*goType
	byName map[string]*goType
	consts []*goConst
	funcs  []*ast.FuncDecl
	vars   map[string]ast.Expr
}

type goType struct {
	name    string
	doc     string
	markers []string // the comment's lines that begin with +
	fields  []goField
	alias   string // of a type that is no struct, the type it is of
}

type goField struct {
	name     string
	jsonName string
	typ      ast.Expr
	doc      string
	markers  []string
	optional bool
	inline   bool
}

type goConst struct {
	name  string
	typ   string // "" if untyped
	value string
	doc   string
	// with is the constant whose comment also covers this one, as they stand
	// together below it.
	with *goConst
}

// parseGo reads the package in dir. siblings are packages whose constants its own
// may be made of, by the names they are imported as.
func parseGo(dir string, siblings map[string]*goPackage) (*goPackage, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		return nil, err
	}
	p := &goPackage{byName: map[string]*goType{}, vars: map[string]ast.Expr{}}
	fset := token.NewFileSet()
	values := map[string]ast.Expr{}
	specs := map[*goConst]ast.Expr{}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") || strings.HasPrefix(filepath.Base(name), "zz_generated") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			return nil, err
		}
		f, err := parser.ParseFile(fset, name, src, parser.ParseComments)
		if err != nil {
			return nil, err
		}
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.FuncDecl:
				p.funcs = append(p.funcs, d)
			case *ast.GenDecl:
				switch d.Tok {
				case token.TYPE:
					p.addTypes(d, f.Comments)
				case token.VAR:
					for _, s := range d.Specs {
						if v := s.(*ast.ValueSpec); len(v.Values) == 1 {
							p.vars[v.Names[0].Name] = v.Values[0]
						}
					}
				case token.CONST:
					for c, v := range p.addConsts(d, fset) {
						values[c.name], specs[c] = v, v
					}
				}
			}
		}
	}
	if len(p.types) == 0 && len(p.consts) == 0 {
		return nil, fmt.Errorf("%s: no Go types or constants", dir)
	}
	// Constants that are no strings are left out.
	p.consts = slices.DeleteFunc(p.consts, func(c *goConst) bool {
		v, ok := stringValue(specs[c], values, siblings)
		c.value = v
		return !ok
	})
	return p, nil
}

func (p *goPackage) addTypes(d *ast.GenDecl, comments []*ast.CommentGroup) {
	for _, s := range d.Specs {
		s := s.(*ast.TypeSpec)
		group := s.Doc
		if group == nil {
			group = d.Doc
		}
		t := &goType{name: s.Name.Name}
		t.doc, t.markers = comment(group)
		// Markers stand in a comment of their own above the type's.
		if group != nil {
			if i := slices.Index(comments, group); i > 0 {
				if doc, markers := comment(comments[i-1]); doc == "" {
					t.markers = append(markers, t.markers...)
				}
			}
		}
		switch typ := s.Type.(type) {
		case *ast.StructType:
			for _, f := range typ.Fields.List {
				t.fields = append(t.fields, structField(f)...)
			}
		case *ast.Ident:
			t.alias = typ.Name
		default:
			t.alias = "object"
		}
		p.types = append(p.types, t)
		p.byName[t.name] = t
	}
}

func structField(f *ast.Field) []goField {
	var tag reflect.StructTag
	if f.Tag != nil {
		s, _ := strconv.Unquote(f.Tag.Value)
		tag = reflect.StructTag(s)
	}
	jsonName, options, _ := strings.Cut(tag.Get("json"), ",")
	if jsonName == "-" {
		return nil
	}
	doc, markers := comment(f.Doc)
	field := goField{jsonName: jsonName, typ: f.Type, doc: doc, markers: markers,
		optional: slices.Contains(markers, "+optional") || strings.Contains(options, "omitempty"),
		inline:   strings.Contains(options, "inline")}
	if len(f.Names) == 0 {
		field.name = typeName(f.Type)
		return []goField{field}
	}
	field.name = f.Names[0].Name
	return []goField{field}
}

// addConsts adds the constants of d and returns their expressions.
func (p *goPackage) addConsts(d *ast.GenDecl, fset *token.FileSet) map[*goConst]ast.Expr {
	added := map[*goConst]ast.Expr{}
	var above *goConst // the constant on the line before, or the one whose comment it shares
	line := 0
	for i, s := range d.Specs {
		s := s.(*ast.ValueSpec)
		if len(s.Names) != 1 || len(s.Values) != 1 {
			continue
		}
		c := &goConst{name: s.Names[0].Name}
		if s.Type != nil {
			c.typ = typeName(s.Type)
		}
		c.doc, _ = comment(s.Doc)
		// The comment of a whole block is its first constant's, or its first constants'.
		if c.doc == "" && i == 0 {
			c.doc, _ = comment(d.Doc)
		}
		at := fset.Position(s.Pos()).Line
		if c.doc == "" && above != nil && at == line+1 {
			// A comment that begins with the constant above is about that alone.
			if !strings.HasPrefix(above.doc, above.name) && above.doc != "" {
				c.with = above
			}
		} else {
			above = c
		}
		line = fset.Position(s.End()).Line
		p.consts = append(p.consts, c)
		added[c] = s.Values[0]
	}
	return added
}

// comment returns the text of a comment, and its markers apart.
func comment(g *ast.CommentGroup) (text string, markers []string) {
	if g == nil {
		return "", nil
	}
	var lines []string
	for line := range strings.Lines(g.Text()) {
		if strings.HasPrefix(line, "+") {
			markers = append(markers, strings.TrimSpace(line))
			continue
		}
		lines = append(lines, line)
	}
	return strings.TrimSpace(strings.Join(lines, "")), markers
}

// stringValue evaluates a string constant.
func stringValue(e ast.Expr, values map[string]ast.Expr, siblings map[string]*goPackage) (string, bool) {
	switch e := e.(type) {
	case *ast.BasicLit:
		if e.Kind != token.STRING {
			return "", false
		}
		s, err := strconv.Unquote(e.Value)
		return s, err == nil
	case *ast.Ident:
		if v, ok := values[e.Name]; ok {
			return stringValue(v, values, siblings)
		}
	case *ast.BinaryExpr:
		x, okX := stringValue(e.X, values, siblings)
		y, okY := stringValue(e.Y, values, siblings)
		return x + y, okX && okY
	case *ast.SelectorExpr:
		if s := siblings[typeName(e.X)]; s != nil {
			for _, c := range s.consts {
				if c.name == e.Sel.Name {
					return c.value, true
				}
			}
		}
	}
	return "", false
}

// typeName is a type's name, with its package's if it has one.
func typeName(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.StarExpr:
		return typeName(e.X)
	case *ast.SelectorExpr:
		return typeName(e.X) + "." + e.Sel.Name
	}
	return ""
}

// stringList is the value of a []string variable with literal elements.
func (p *goPackage) stringList(name string) []string {
	lit, ok := p.vars[name].(*ast.CompositeLit)
	if !ok {
		return nil
	}
	var list []string
	for _, e := range lit.Elts {
		if s, ok := stringValue(e, nil, nil); ok {
			list = append(list, s)
		}
	}
	return list
}
