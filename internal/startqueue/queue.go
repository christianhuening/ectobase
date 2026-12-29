// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package startqueue

import (
	"container/list"
	"sync"
	"sync/atomic"
	"time"

	"k8s.io/client-go/util/workqueue"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/controller/priorityqueue"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

type request = reconcile.Request

func prefer(opts controller.Options, starting func(client.ObjectKey) bool) controller.Options {
	opts.NewQueue = func(name string, limiter workqueue.TypedRateLimiter[request]) workqueue.TypedRateLimitingInterface[request] {
		if limiter == nil {
			limiter = workqueue.NewTypedItemExponentialFailureRateLimiter[request](5*time.Millisecond, 1000*time.Second)
		}
		r := &order{waiting: make(map[request]*turn), taken: make(map[request]int), lines: make(map[class]*list.List)}
		q := &queue{order: r, limiter: limiter, starting: starting}
		q.TypedInterface = workqueue.NewTypedWithConfig(workqueue.TypedQueueConfig[request]{Name: name, Queue: r})
		q.later = workqueue.NewTypedDelayingQueueWithConfig(workqueue.TypedDelayingQueueConfig[*turn]{
			Name: name, Logger: &opts.Logger,
			Queue: wake{TypedInterface: workqueue.NewTyped[*turn](), ready: q.ready},
		})
		return q
	}
	return opts
}

// The workqueue owns dirty keys and serializes each namespace and name.
// A turn lasts from its first event until Pop. A delayed wake is for
// that turn alone, even if an immediate event has run it in the meantime.
type queue struct {
	workqueue.TypedInterface[request]
	order    *order
	later    workqueue.TypedDelayingInterface[*turn]
	limiter  workqueue.TypedRateLimiter[request]
	starting func(client.ObjectKey) bool
	active   atomic.Bool
}

type wake struct {
	workqueue.TypedInterface[*turn]
	ready func(*turn)
}

func (w wake) Add(t *turn) { w.ready(t) }

func (q *queue) Add(k request) { q.AddWithOpts(priorityqueue.AddOpts{}, k) }

func (q *queue) AddAfter(k request, d time.Duration) {
	q.AddWithOpts(priorityqueue.AddOpts{After: d}, k)
}

func (q *queue) AddRateLimited(k request) {
	q.AddWithOpts(priorityqueue.AddOpts{RateLimited: true}, k)
}

func (q *queue) Forget(k request)          { q.limiter.Forget(k) }
func (q *queue) NumRequeues(k request) int { return q.limiter.NumRequeues(k) }

func (q *queue) ShutDown() {
	q.later.ShutDown()
	q.TypedInterface.ShutDown()
}

// As in controller-runtime's priority queue, shutdown ends dispatch.
func (q *queue) ShutDownWithDrain() { q.ShutDown() }

func (q *queue) AddWithOpts(o priorityqueue.AddOpts, items ...request) {
	if q.ShuttingDown() {
		return
	}
	for _, k := range items {
		d := o.After
		if o.RateLimited {
			if wait := q.limiter.When(k); d == 0 || wait < d {
				d = wait
			}
		}

		// During startup another watch may still need to sync. Never
		// wait for its cache in an event handler or under a queue lock.
		var c class
		if o.Priority != nil {
			c.priority = *o.Priority
		} else if !o.RateLimited && d <= 0 && q.active.Load() {
			c.start = q.starting(k.NamespacedName)
		}
		t := q.order.add(k, c)
		if t == nil {
			continue
		}
		if d > 0 {
			q.later.AddAfter(t, d)
		} else {
			q.ready(t)
		}
	}
}

// An event that wakes a delayed turn and the delay itself can race.
// Give the workqueue the key just once. Never call it under order.mu.
func (q *queue) ready(t *turn) {
	q.order.mu.Lock()
	already := t.ready
	t.ready = true
	q.order.mu.Unlock()
	if !already {
		q.TypedInterface.Add(t.key)
	}
}

func (q *queue) GetWithPriority() (request, int, bool) {
	if q.ShuttingDown() {
		return request{}, 0, true
	}
	q.active.Store(true)
	k, closed := q.TypedInterface.Get()
	if closed {
		return k, 0, true
	}
	q.order.mu.Lock()
	p := q.order.taken[k]
	delete(q.order.taken, k)
	q.order.mu.Unlock()
	if q.ShuttingDown() {
		q.Done(k)
		return request{}, 0, true
	}
	return k, p, false
}

func (q *queue) Get() (request, bool) {
	k, _, closed := q.GetWithPriority()
	return k, closed
}

// Only ordinary events (priority zero) can get an earlier turn. Keep
// that preference separate from the priority a controller gives a retry.
type class struct {
	priority int
	start    bool
}

type turn struct {
	key request
	class
	ready   bool
	element *list.Element
}

// order is the ready storage of client-go's workqueue. Each class has
// one FIFO. A worker chooses between classes, never scans the backlog.
type order struct {
	mu          sync.Mutex
	waiting     map[request]*turn
	taken       map[request]int
	lines       map[class]*list.List
	consecutive int
	n           int
}

func (r *order) add(k request, c class) *turn {
	r.mu.Lock()
	defer r.mu.Unlock()
	t := r.waiting[k]
	if t == nil {
		t = &turn{key: k, class: c}
		r.waiting[k] = t
	} else if c.priority > t.priority || c.priority == t.priority && c.start && !t.start {
		// Only a promotion changes the position of a queued turn.
		if t.element != nil {
			r.remove(t)
			t.class = c
			r.append(t)
		} else {
			t.class = c
		}
	}
	// A promotion can change the order, but an event cannot delay
	// a turn that is already ready, even behind a busy worker.
	if t.ready {
		return nil
	}
	return t
}

func (r *order) append(t *turn) {
	if r.lines[t.class] == nil {
		r.lines[t.class] = list.New()
	}
	t.element = r.lines[t.class].PushBack(t)
}

func (r *order) remove(t *turn) {
	l := r.lines[t.class]
	l.Remove(t.element)
	if l.Len() == 0 {
		delete(r.lines, t.class)
	}
	t.element = nil
}

// Len, Push and Pop are serialized by the workqueue. An event for
// a busy key reaches Push only when its previous pass calls Done.
func (r *order) Len() int { return r.n }

func (r *order) Touch(request) {} // ready admits each turn just once.

func (r *order) Push(k request) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.append(r.waiting[k])
	r.n++
}

func (r *order) Pop() request {
	r.mu.Lock()
	defer r.mu.Unlock()
	// After four starts let ordinary work through. If no such work
	// waits, starts continue. An initial list or resync still goes last.
	var next *turn
	for c, l := range r.lines {
		if next == nil || c.priority > next.priority || c.priority == next.priority && c.start == (r.consecutive < 4) {
			next = l.Front().Value.(*turn)
		}
	}
	if next.start {
		r.consecutive++
	} else {
		r.consecutive = 0
	}
	r.remove(next)
	r.n--
	delete(r.waiting, next.key)
	r.taken[next.key] = next.priority
	return next.key
}
