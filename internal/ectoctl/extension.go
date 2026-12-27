// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package ectoctl

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/spf13/cobra"
)

// extensionPrefix begins the name of a program that is a command of ectoctl.
const extensionPrefix = "ectoctl-"

func findExtension(name string) (string, error) {
	if name == "" || strings.HasPrefix(name, "-") || strings.ContainsRune(name, filepath.Separator) {
		return "", exec.ErrNotFound
	}
	return exec.LookPath(extensionPrefix + name)
}

// startExtension becomes the program at path, so that signals, the terminal and the exit
// status are its own.
func startExtension(path string, args []string) (int, error) {
	err := syscall.Exec(path, append([]string{filepath.Base(path)}, args...), os.Environ())
	return exitFailed, fmt.Errorf("starting %s: %w", path, err)
}

// extensionOf is the program that args ask for, "" if root has the command itself, and the
// arguments for it. "help NAME" is its --help.
func (a *app) extensionOf(root *cobra.Command, args []string) (path string, rest []string) {
	if len(args) == 0 {
		return "", nil
	}
	name, rest := args[0], args[1:]
	if name == "help" && len(rest) == 1 {
		name, rest = rest[0], []string{"--help"}
	}
	// Its own come first. cobra adds these two itself, when it runs.
	if slices.Contains([]string{"help", "completion", cobra.ShellCompRequestCmd, cobra.ShellCompNoDescRequestCmd}, name) {
		return "", nil
	}
	for _, c := range root.Commands() {
		if c.Name() == name {
			return "", nil
		}
	}
	path, err := a.find(name)
	if err != nil {
		return "", nil
	}
	return path, rest
}

// extensions are the names of those in the PATH.
func extensions() []string {
	var names []string
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			name, ok := strings.CutPrefix(e.Name(), extensionPrefix)
			if !ok {
				continue
			}
			if _, err := findExtension(name); err == nil {
				names = append(names, name)
			}
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// help adds the extensions to the help of the root command.
func (a *app) help(standard func(*cobra.Command, []string)) func(*cobra.Command, []string) {
	return func(cmd *cobra.Command, args []string) {
		standard(cmd, args)
		if cmd.HasParent() {
			return
		}
		names := extensions()
		if len(names) == 0 {
			a.done("\nExtensions: no program ectoctl-NAME is in the PATH.")
			return
		}
		a.done("\nExtensions, from the PATH:")
		for _, name := range names {
			path, _ := findExtension(name)
			a.done("  %-11s %s", name, path)
		}
	}
}

func (a *app) helpCommand(root *cobra.Command) *cobra.Command {
	return &cobra.Command{
		Use:   "help [COMMAND]",
		Short: "Show the help of a command, and which extensions there are",
		RunE: func(_ *cobra.Command, args []string) error {
			cmd, rest, err := root.Find(args)
			if err != nil || len(rest) > 0 {
				return usagef("there is no command %q", strings.Join(args, " "))
			}
			cmd.InitDefaultHelpFlag()
			return cmd.Help()
		},
	}
}
