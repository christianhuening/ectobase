// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

// Package ectoctl is the command ectoctl.
//
// It uses the API that everybody uses, with the caller's kubeconfig, and keeps no state: it can
// do nothing that kubectl cannot. Each command that changes something prints with --dry-run the
// kubectl commands that do the same.
package ectoctl

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	utilnet "k8s.io/apimachinery/pkg/util/net"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"

	"github.com/ectobase/ectobase/client-go/clientset/versioned"
)

// The exit statuses. An extension has its own.
const (
	exitDone        = 0
	exitFailed      = 1   // it did not happen, or was refused
	exitUsage       = 2   // the command line is wrong
	exitNotYet      = 3   // it was asked for, and was not over within --timeout
	exitInterrupted = 130 // ^C, or another signal
)

const exitHelp = `Exit status: 0 done, 1 refused or failed, 2 a wrong command line,
3 asked for but not over within --timeout, 130 interrupted.`

// IO is where the command reads and writes. Terminal says whether In is a terminal, so that
// somebody can answer a question.
type IO struct {
	In       io.Reader
	Out, Err io.Writer
	Terminal bool
	// Raw makes the terminal pass on every key, until restore. nil: In or Out is no terminal.
	Raw func() (restore func(), err error)
}

// app is one call of ectoctl.
type app struct {
	IO
	kubeconfig, context, namespace string

	// poll is how often a wait looks, settle how long a refusal that was there before may
	// be that of an earlier request, and takeBack how long taking a move back may take.
	poll, settle, takeBack time.Duration
	// find looks for an extension in the PATH, and start becomes it.
	find  func(name string) (string, error)
	start func(path string, args []string) (int, error)
}

// Main runs ectoctl with args, without the name of the program, and returns its exit status.
func Main(ctx context.Context, streams IO, args []string) int {
	a := &app{IO: streams, poll: time.Second, settle: 15 * time.Second, takeBack: 30 * time.Second, find: findExtension, start: startExtension}
	return a.main(ctx, args)
}

func (a *app) main(ctx context.Context, args []string) int {
	root := a.root()
	if path, rest := a.extensionOf(root, args); path != "" {
		code, err := a.start(path, rest)
		if err != nil {
			return a.fail(err)
		}
		return code
	}
	root.SetArgs(args)
	return a.fail(root.ExecuteContext(ctx))
}

// usageError is an error of the command line.
type usageError struct{ error }

func usagef(format string, args ...any) error { return usageError{fmt.Errorf(format, args...)} }

// errInterrupted is the error of a wait that a signal ended.
var errInterrupted = errors.New("interrupted")

// notYet is the error of a wait that did not end in time.
type notYet struct{ error }

// fail says what err is, and returns the exit status for it.
func (a *app) fail(err error) int {
	if err == nil {
		return exitDone
	}
	if e := (exitStatus{}); errors.As(err, &e) {
		if e.err != nil {
			a.say("error: %s", e.err)
		}
		return e.code
	}
	code := exitFailed
	switch {
	case errors.As(err, &usageError{}):
		code = exitUsage
	case errors.As(err, &notYet{}):
		code = exitNotYet
	case errors.Is(err, errInterrupted):
		code = exitInterrupted
	case errors.Is(err, context.Canceled):
		code, err = exitInterrupted, errInterrupted
	}
	_, _ = fmt.Fprintf(a.Err, "error: %s\n", strings.ReplaceAll(err.Error(), "\n", "\n  "))
	return code
}

func (a *app) root() *cobra.Command {
	cobra.EnableCommandSorting = false
	root := &cobra.Command{
		Use:   "ectoctl",
		Short: "Work with the VMs, cells and hosts of ectobase",
		Long: `ectoctl shows why a VM waits, switches VMs on and off, moves them, opens their
consoles, and does an operator's work with cells and hosts. For the rest use kubectl. It
takes kubectl's kubeconfig and contexts.

A command NAME that ectoctl does not have starts the program ectoctl-NAME from the PATH.

` + exitHelp,
		SilenceErrors: true,
		SilenceUsage:  true,
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) == 0 {
				return nil
			}
			if _, err := a.find(args[0]); err == nil {
				return usagef("the extension %s takes its flags after its name: ectoctl %s ...", args[0], args[0])
			}
			return usagef("there is no command %q, and no program ectoctl-%s in the PATH; see ectoctl help", args[0], args[0])
		},
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
		ValidArgsFunction: func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
			return extensions(), cobra.ShellCompDirectiveNoFileComp
		},
	}
	root.SetIn(a.In)
	root.SetOut(a.Out)
	root.SetErr(a.Err)
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return usageError{err} })
	fs := root.PersistentFlags()
	fs.StringVar(&a.kubeconfig, "kubeconfig", "", "The kubeconfig, as for kubectl: $KUBECONFIG or ~/.kube/config if empty.")
	fs.StringVar(&a.context, "context", "", "The context of the kubeconfig. Empty is the current one.")
	fs.StringVarP(&a.namespace, "namespace", "n", "", "The namespace. Empty is that of the context.")
	complete := func(contexts bool) cobra.CompletionFunc {
		return func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
			var names []string
			if raw, err := a.config().RawConfig(); err == nil && contexts {
				for name := range raw.Contexts {
					names = append(names, name)
				}
			}
			return names, cobra.ShellCompDirectiveNoFileComp
		}
	}
	_ = root.RegisterFlagCompletionFunc("context", complete(true)) // fails for an unknown flag only
	_ = root.RegisterFlagCompletionFunc("namespace", complete(false))

	root.AddGroup(&cobra.Group{ID: "users", Title: "VMs, at central:"},
		&cobra.Group{ID: "operators", Title: "For operators:"})
	add := func(group string, cmds ...*cobra.Command) {
		for _, c := range cmds {
			c.GroupID = group
			root.AddCommand(c)
		}
	}
	add("users", a.statusCommand(), a.startCommand(), a.stopCommand(), a.restartCommand(), a.moveCommand(), a.consoleCommand())
	add("operators", a.cellCommand(), a.hostCommand(), a.recoverCommand(), a.confirmOffCommand(), a.readmitCommand())
	root.SetHelpFunc(a.help(root.HelpFunc()))
	root.SetHelpCommand(a.helpCommand(root))
	return root
}

// exact are n arguments, which the usage of the command names.
func exact(n int) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) != n {
			return usagef("usage: %s", cmd.UseLine())
		}
		return nil
	}
}

// group is a command that only has others.
func group(use, short, long string, cmds ...*cobra.Command) *cobra.Command {
	g := &cobra.Command{Use: use, Short: short, Long: long,
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				return usagef("%s has no command %q; see %s --help", cmd.CommandPath(), args[0], cmd.CommandPath())
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() }}
	g.AddCommand(cmds...)
	return g
}

func (a *app) config() clientcmd.ClientConfig {
	rules := clientcmd.NewDefaultClientConfigLoadingRules()
	rules.ExplicitPath = a.kubeconfig
	rules.MigrationRules = nil // it only reads
	return clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules, &clientcmd.ConfigOverrides{
		CurrentContext: a.context, Context: clientcmdapi.Context{Namespace: a.namespace}})
}

// target is what a command works on: an API server and a namespace.
type target struct {
	*app
	client versioned.Interface
	config *rest.Config
	ns     string
}

// connect finds the API server and the namespace. It does not ask the server yet.
func (a *app) connect() (*target, error) {
	loader := a.config()
	config, err := loader.ClientConfig()
	if clientcmd.IsEmptyConfig(err) {
		return nil, errors.New("there is no kubeconfig: set KUBECONFIG, or use --kubeconfig")
	}
	if err != nil {
		return nil, err
	}
	ns, _, err := loader.Namespace()
	if err != nil {
		return nil, err
	}
	config = rest.CopyConfig(config)
	config.UserAgent = "ectoctl"
	config.Timeout = 30 * time.Second // of each request
	config.WarningHandler = rest.NoWarnings{}
	c, err := versioned.NewForConfig(config)
	if err != nil {
		return nil, err
	}
	return &target{app: a, client: c, config: config, ns: ns}, nil
}

// missing says what a NotFound of an object of kind means: that the object is not there, or
// that this API server does not have the kind at all. side is where it is.
func (t *target) missing(err error, kind, name, side string) error {
	if !apierrors.IsNotFound(err) {
		return err
	}
	if notServed(err) {
		return fmt.Errorf("this API server has no %ss: they are %s. Choose its context with --context", kind, side)
	}
	if kind == "ComputeCell" || kind == "Host" {
		return fmt.Errorf("there is no %s %s", kind, name)
	}
	return fmt.Errorf("there is no %s %s in the namespace %s", kind, name, t.ns)
}

const (
	atCentral = "in central, at the ectobase API"
	atTheCell = "in the API of their cell"
)

// notServed reports whether err is the answer of an API server that does not have the kind.
func notServed(err error) bool {
	// Without a name it is no answer about an object. For a name the client adds a cause.
	status := apierrors.APIStatus(nil)
	if !apierrors.IsNotFound(err) || !errors.As(err, &status) {
		return false
	}
	d := status.Status().Details
	return d == nil || d.Name == "" || slices.ContainsFunc(d.Causes, func(c metav1.StatusCause) bool { return c.Type == metav1.CauseTypeUnexpectedServerResponse })
}

// passing reports whether err may be gone at the next attempt.
func passing(err error) bool {
	return apierrors.IsTimeout(err) || apierrors.IsServerTimeout(err) || apierrors.IsTooManyRequests(err) ||
		apierrors.IsServiceUnavailable(err) || apierrors.IsInternalError(err) ||
		utilnet.IsConnectionRefused(err) || utilnet.IsConnectionReset(err) || utilnet.IsProbableEOF(err) || utilnet.IsTimeout(err) ||
		errors.Is(err, context.DeadlineExceeded)
}

// wait looks until look says that it is done, and prints what it waits for whenever that
// changes. what completes "... after 10m0s": what did not happen.
func (a *app) wait(ctx context.Context, timeout time.Duration, what string, look func(context.Context) (done bool, waits string, err error)) error {
	end := time.Now().Add(timeout)
	said := ""
	for {
		done, waits, err := look(ctx)
		switch {
		case ctx.Err() != nil:
			return errInterrupted
		case err != nil && !passing(err):
			return err
		case err != nil:
			waits = "the API server does not answer: " + err.Error()
		case done:
			return nil
		}
		if waits != "" && waits != said {
			said = waits
			a.say("  %s", waits)
		}
		if !time.Now().Before(end) {
			if said != "" {
				what += ": " + said
			}
			return notYet{fmt.Errorf("after %s %s", timeout, what)}
		}
		select {
		case <-ctx.Done():
			return errInterrupted
		case <-time.After(a.poll):
		}
	}
}

// say tells what goes on. The result alone goes to Out.
func (a *app) say(format string, args ...any) { _, _ = fmt.Fprintf(a.Err, format+"\n", args...) }

// done prints the result.
func (a *app) done(format string, args ...any) { _, _ = fmt.Fprintf(a.Out, format+"\n", args...) }

// claim is what has to be true before an operator's order, and the flag that says so
// without a terminal.
type claim struct {
	text string
	flag string
	set  bool
}

// confirm has somebody say that c is true.
func (a *app) confirm(c claim) error {
	if c.set {
		return nil
	}
	a.say("%s\n", c.text)
	if !a.Terminal {
		return usagef("this needs a confirmation, and there is no terminal to ask at: use --%s if it is so", c.flag)
	}
	_, _ = fmt.Fprint(a.Err, "Is that so? Only \"yes\" confirms it: ")
	answer, err := bufio.NewReader(a.In).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if strings.TrimSpace(answer) != "yes" {
		return errors.New("not confirmed, and nothing was changed")
	}
	return nil
}

// waitFlags are the flags of a command that waits for what it asked for.
type waitFlags struct {
	wait    bool
	timeout time.Duration
}

func (w *waitFlags) add(cmd *cobra.Command, timeout time.Duration, always bool) {
	w.wait = true
	if !always {
		cmd.Flags().BoolVar(&w.wait, "wait", true, "Wait until it is done.")
	}
	cmd.Flags().DurationVar(&w.timeout, "timeout", timeout, "How long to wait. What was asked for goes on after that.")
}

func dryRunFlag(cmd *cobra.Command) *bool {
	return cmd.Flags().Bool("dry-run", false, "Change nothing, and print the kubectl commands that do the same.")
}
