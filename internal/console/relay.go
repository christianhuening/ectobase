// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package console

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"

	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
)

// maxBacklog is how much output waits for a user who does not read. What comes beyond it is
// lost to them, and the VM is never held up.
const maxBacklog = 256 << 10

// Relay passes bytes on between the user and the VM until one side ends, end says something or
// ctx is done, and closes both. It returns how the session ended: nil if the user left.
//
// judge gives an end of the VM's side its true reason, from the records. Every so often it is
// asked with nil, and ends the session with what it returns. It may be nil.
func Relay(ctx context.Context, user, vm Side, every time.Duration, judge func(context.Context, *End) *End) *End {
	if judge == nil {
		judge = func(_ context.Context, end *End) *End { return end }
	}
	var (
		left    = make(chan error, 1)
		ended   = make(chan *End, 1)
		flushed = make(chan struct{})
		out     = &backlog{}
	)
	out.more.L = &out.mu
	go func() {
		for {
			b, err := user.Read()
			if err != nil {
				left <- err
				return
			}
			_ = vm.Write(b) // reading it says why it failed; the user is read until they are gone
		}
	}()
	go func() {
		for {
			b, err := vm.Read()
			if err != nil {
				ended <- asEnd(err)
				return
			}
			out.put(b)
		}
	}()
	go func() {
		defer close(flushed)
		for b := out.take(); b != nil; b = out.take() {
			if user.Write(b) != nil {
				return // reading them says why
			}
		}
	}()
	look := time.NewTicker(every)
	defer look.Stop()
	var end *End
	for over := false; !over; {
		select {
		case err := <-left:
			if !errors.Is(err, io.EOF) {
				end = asEnd(err)
			}
			over = true
		case end = <-ended:
			end, over = judge(ctx, end), true
		case <-look.C:
			end = judge(ctx, nil)
			over = end != nil
		case <-ctx.Done():
			end, over = asEnd(context.Cause(ctx)), true
		}
	}
	vm.Close(nil)
	out.close()
	select {
	case <-flushed: // the user has seen what came before the end
	case <-time.After(lastWords):
	}
	user.Close(end)
	return end
}

// asEnd is err as an End.
func asEnd(err error) *End {
	if end := (*End)(nil); errors.As(err, &end) {
		return end
	}
	return &End{Reason: runtimev1alpha1.ConsoleUnreachable, Message: "the connection broke", Cause: err}
}

// backlog is output that the user has not read yet.
type backlog struct {
	mu     sync.Mutex
	more   sync.Cond
	b      []byte
	closed bool
}

// put adds b, or loses it if there is no room.
func (q *backlog) put(b []byte) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.b)+len(b) <= maxBacklog {
		q.b = append(q.b, b...)
		q.more.Signal()
	}
}

// take waits for output, and returns all there is: nil once it is closed and empty.
func (q *backlog) take() []byte {
	q.mu.Lock()
	defer q.mu.Unlock()
	for len(q.b) == 0 && !q.closed {
		q.more.Wait()
	}
	b := q.b
	q.b = nil
	return b
}

func (q *backlog) close() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.closed = true
	q.more.Signal()
}
