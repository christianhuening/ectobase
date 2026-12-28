// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

// Command report prints what ./test/load measured of disks as a table, and how it compares with
// the same of another version.
//
//	go run ./test/load/report RESULTS [BASELINE]
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
)

type times struct {
	N        int
	P50, P99 float64
}

// result has what the table needs of a line that ./test/load writes.
type result struct {
	Row, Phase        string
	Cells, Hosts, VMs int
	Machine           struct{ CPU, Load string }
	Busiest           string
	Busy, CaughtUp    float64
	Runs, Shown       times
	Central, Cell     struct{ PerMove float64 }
	Limits            []struct {
		Client, Kind string
		Reached      float64
	}
	Disks *struct {
		N        int
		Took     map[string]times
		Requests map[string]float64
	}
	Moves *struct {
		Rate                  float64
		Pending               int
		Detach, Attach, Total times
	}
}

func (r *result) key() string {
	return fmt.Sprintf("%s %dx%dx%d: %s", r.Row, r.Cells, r.Hosts/max(r.Cells, 1), r.VMs, r.Phase)
}

func main() {
	if err := run(os.Stdout, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "report:", err)
		os.Exit(1)
	}
}

func run(w io.Writer, args []string) error {
	if len(args) < 1 || len(args) > 2 {
		return fmt.Errorf("want RESULTS [BASELINE], the results.jsonl of one or two runs")
	}
	results, err := read(args[0])
	if err != nil {
		return err
	}
	before := map[string]*result{}
	if len(args) == 2 {
		base, err := read(args[1])
		if err != nil {
			return err
		}
		for _, r := range base {
			before[r.key()] = r // of repeated runs, the last one
		}
		if a, b := base[0].Machine.CPU, results[0].Machine.CPU; a != b {
			_, _ = fmt.Fprintf(w, "Measured on different machines, %s and %s: only the requests compare.\n\n", a, b)
		}
	}
	t := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(t, "RUN\tREQUESTS EACH, CENTRAL\tTHE CELLS\tMEDIAN / 99%, S\tNEW MACHINE RUNS AFTER, S\tMACHINE OF LOST HOST RUNS AFTER, S\tBUSIEST CONTROLLER\tCLIENT AT ITS LIMIT\tLOAD")
	for _, r := range results {
		cells := r.cells()
		if old := before[r.key()]; old != nil {
			for i, was := range old.cells() {
				if was != cells[i] {
					cells[i] = was + " -> " + cells[i]
				}
			}
		}
		_, _ = fmt.Fprintf(t, "%s\t%s\n", r.key(), strings.Join(cells, "\t"))
	}
	return t.Flush()
}

func (r *result) cells() []string {
	central, cell, took := "-", "-", []string{}
	add := func(what string, t times) {
		if t.N > 0 {
			took = append(took, fmt.Sprintf("%s %.2f / %.2f", what, t.P50, t.P99))
		}
	}
	if d := r.Disks; d != nil {
		if d.N > 0 {
			central = fmt.Sprintf("%.0f r, %.0f w", d.Requests["central read"], d.Requests["central write"])
			cell = fmt.Sprintf("%.0f r, %.0f w", d.Requests["cells read"], d.Requests["cells write"])
		}
		add("attach", d.Took["attach"])
		add("detach", d.Took["detach"])
	}
	if m := r.Moves; m != nil {
		central, cell = fmt.Sprintf("%.0f in all", r.Central.PerMove), fmt.Sprintf("%.0f in all", r.Cell.PerMove)
		add("attach", m.Attach)
		add("detach", m.Detach)
		add(fmt.Sprintf("move at %.3g a second, %d late,", m.Rate, m.Pending), m.Total)
	}
	if r.CaughtUp > 0 {
		took = append(took, fmt.Sprintf("caught up %.0f", r.CaughtUp))
	}
	median := func(t times) string {
		if t.N == 0 {
			return "-"
		}
		return fmt.Sprintf("%.2f", t.P50)
	}
	limit := "-"
	if len(r.Limits) > 0 && r.Limits[0].Reached >= 1 {
		limit = fmt.Sprintf("%s, %s", r.Limits[0].Client, r.Limits[0].Kind)
	}
	return []string{central, cell, strings.Join(took, ", "), median(r.Shown), median(r.Runs), fmt.Sprintf("%s %.0f%%", r.Busiest, 100*r.Busy), limit, r.Machine.Load}
}

// read returns the results of file that are of disks.
func read(file string) ([]*result, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var all []*result
	lines := bufio.NewScanner(f)
	lines.Buffer(nil, 16<<20)
	for lines.Scan() {
		r := &result{}
		if err := json.Unmarshal(lines.Bytes(), r); err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
		if r.Disks != nil || r.Moves != nil {
			all = append(all, r)
		}
	}
	if err := lines.Err(); err != nil {
		return nil, err
	}
	if len(all) == 0 {
		return nil, fmt.Errorf("%s has no result of disks", file)
	}
	return all, nil
}
