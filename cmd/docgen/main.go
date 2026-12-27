// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

// Command docgen writes the reference pages of the documentation from the code:
// the API from the comments of its Go types, the ERI from its protobuf files, the
// flags from the programs' help and the chart's values from its values.yaml. Run
// it with make docs-reference.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
)

func main() {
	root := flag.String("root", ".", "The repository.")
	bin := flag.String("bin", "", "The directory with the programs of cmd/.")
	descriptors := flag.String("descriptors", "", "The ERI's descriptors, as buf build --as-file-descriptor-set writes them.")
	out := flag.String("out", "docs/reference", "The directory to write the pages to.")
	flag.Parse()
	if err := run(*root, *bin, *descriptors, *out); err != nil {
		fmt.Fprintln(os.Stderr, "docgen:", err)
		os.Exit(1)
	}
}

func run(root, bin, descriptors, out string) error {
	if bin == "" || descriptors == "" {
		return errors.New("-bin and -descriptors are required")
	}
	eri, err := readERI(descriptors)
	if err != nil {
		return err
	}
	pages, err := apiPages(root, eri)
	if err != nil {
		return err
	}
	more, err := eri.pages(filepath.Join(root, "eri", "eristatus"))
	if err != nil {
		return err
	}
	pages = append(pages, more...)
	if more, err = cliPages(root, bin, filepath.Join(root, "deploy", "helm", "testdata")); err != nil {
		return err
	}
	pages = append(pages, more...)
	chart, err := chartPage(filepath.Join(root, "deploy", "helm", "ectobase", "values.yaml"))
	if err != nil {
		return err
	}
	return write(out, append(pages, chart))
}
