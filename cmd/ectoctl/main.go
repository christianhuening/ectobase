// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

// Command ectoctl shows and changes what is clumsy with kubectl: why a VM waits, its power
// switch, moves, and an operator's work with cells and hosts.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"golang.org/x/term"

	"github.com/ectobase/ectobase/internal/ectoctl"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	// A second ^C ends it at once, also while it takes something back.
	context.AfterFunc(ctx, stop)
	streams := ectoctl.IO{In: os.Stdin, Out: os.Stdout, Err: os.Stderr,
		Terminal: term.IsTerminal(int(os.Stdin.Fd()))}
	if in := int(os.Stdin.Fd()); streams.Terminal && term.IsTerminal(int(os.Stdout.Fd())) {
		streams.Raw = func() (func(), error) {
			was, err := term.MakeRaw(in)
			return func() { _ = term.Restore(in, was) }, err
		}
	}
	os.Exit(ectoctl.Main(ctx, streams, os.Args[1:]))
}
