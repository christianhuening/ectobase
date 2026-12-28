// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package ectoctl

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/ectobase/ectobase/internal/console"
)

// One command on the console of a guest: ectoctl console VM -- COMMAND.
//
// The guest's shell prints markers around it. The echo of the typed line never has one, as the
// line splits each with quotes (echo "ECTO""B<nonce>").
//
//	ECTOR<nonce>              the shell reads input
//	ECTOB<nonce>              the command begins
//	ECTOE<nonce> rc=<status>  the command ended with status

func readyLine(nonce string) string { return `echo "ECTO""R` + nonce + `"` }

// commandLine runs the command in a subshell whose standard input is /dev/null: it never reads
// what is typed after it.
func commandLine(command, nonce string) string {
	return `echo "ECTO""B` + nonce + `"; ( ` + command + ` ) </dev/null; echo "ECTO""E` + nonce + ` rc=$?"`
}

// maxLine caps a typed line well under the line editor of busybox, which keeps at most 1024
// bytes of a line and drops the rest: a longer command would run cut short.
const maxLine = 900

// resend is how often the shell is asked whether it is there: a guest that boots drops input.
const resend = 2 * time.Second

// checkCommand refuses a command that a console does not take as one line: one that is too
// long, or that has a control byte, which would end the line or edit it.
func checkCommand(command string) error {
	for i := range len(command) {
		if b := command[i]; b < 0x20 || b == 0x7f {
			return fmt.Errorf("the command has the control byte %#02x at offset %d, which a console takes for a key", b, i)
		}
	}
	if n := len(commandLine(command, newNonce())); n > maxLine {
		return fmt.Errorf("the command is %d bytes too long for a line of a console", n-maxLine)
	}
	return nil
}

func newNonce() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// normalize turns the terminal's line endings into "\n".
func normalize(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "")
}

func isReady(out, nonce string) bool {
	return strings.Contains(normalize(out), "ECTOR"+nonce+"\n")
}

// result is the command's output and status, once its end is in the console's output.
func result(out, nonce string) (body string, status int, done bool) {
	_, rest, ok := strings.Cut(normalize(out), "ECTOB"+nonce+"\n")
	if !ok {
		return "", 0, false
	}
	body, rest, ok = strings.Cut(rest, "ECTOE"+nonce+" rc=")
	if !ok {
		return "", 0, false
	}
	line, _, ok := strings.Cut(rest, "\n")
	if !ok {
		return "", 0, false
	}
	status, err := strconv.Atoi(strings.TrimSpace(line))
	return body, status, err == nil
}

// lastLines is the last n lines of s.
func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(normalize(s), "\n"), "\n")
	return strings.Join(lines[max(0, len(lines)-n):], "\n")
}

// exitStatus is the end of a command on a console: its status, or one of these two.
type exitStatus struct {
	code int
	err  error // nil: the command itself ended
}

func (e exitStatus) Error() string { return fmt.Sprint(e.err) }

const (
	exitNotTyped = 254 // running it again cannot run it twice
	exitUnknown  = 255 // it may have run, or run still
)

// run types command once into the guest's shell, and prints what comes. Until then it waits for
// the VM as an interactive session does.
func (c *consoles) run(ctx context.Context, command string) error {
	ctx, cancel := context.WithTimeoutCause(ctx, c.timeout, fmt.Errorf("it took longer than %s", c.timeout))
	defer cancel()
	for {
		conn, err := c.next(ctx)
		if err == nil {
			c.ever = true
			var typed bool
			if typed, err = c.attempt(ctx, conn, command, newNonce()); err == nil || typed {
				return err
			}
			if ctx.Err() == nil {
				var again bool
				if err, again = c.waits(err); again && c.rest(ctx) == nil {
					continue
				}
			}
		}
		if ctx.Err() != nil {
			err = context.Cause(ctx)
			if c.said != "" {
				err = fmt.Errorf("%w: %s", err, c.said)
			}
		}
		return exitStatus{exitNotTyped, fmt.Errorf("the command was not typed: %w", err)}
	}
}

// attempt types ^C, which clears what an earlier session left on the line, asks for the shell
// until it answers, and then types the command. typed says that the guest may have it.
func (c *consoles) attempt(ctx context.Context, conn *console.Conn, command, nonce string) (typed bool, err error) {
	defer conn.Close(nil)
	read, ended := make(chan []byte), make(chan error, 1)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			b, err := conn.Read()
			if err != nil {
				ended <- err
				return
			}
			select {
			case read <- b:
			case <-stop: // Close needs the rest read
			}
		}
	}()
	var out bytes.Buffer
	send := func(s string) { _ = conn.Write([]byte(s)) } // ended says why it failed
	// finish is the end of the attempt for err, or the result, if it came before.
	finish := func(err error) (bool, error) {
		if !typed {
			return false, err
		}
		if body, status, done := result(out.String(), nonce); done {
			_, _ = io.WriteString(c.Out, body)
			if status == 0 {
				return true, nil
			}
			return true, exitStatus{code: status}
		}
		return true, exitStatus{exitUnknown, fmt.Errorf("the outcome of the command is unknown: %w\nThe last output of the console:\n%s", err, lastLines(out.String(), 20))}
	}
	send("\x03")
	var asked time.Time
	seen := 0
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case b := <-read:
			out.Write(b)
		case <-tick.C:
			fresh := out.Len() > seen
			seen = out.Len()
			switch {
			case typed:
				if fresh {
					if _, _, done := result(out.String(), nonce); done {
						return finish(nil)
					}
				}
			case fresh && isReady(out.String(), nonce):
				typed = true
				send(commandLine(command, nonce) + "\n")
			case time.Since(asked) >= resend:
				asked = time.Now()
				send(readyLine(nonce) + "\n")
			}
		case err := <-ended:
			if errors.Is(err, io.EOF) {
				err = errors.New("the server closed the session")
			}
			return finish(err)
		case <-ctx.Done():
			if typed {
				send("\x03")
			}
			return finish(context.Cause(ctx))
		}
	}
}
