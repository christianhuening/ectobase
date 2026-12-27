// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

// Package subresource is the subresource console of an API server: machines/console in
// central, machineinstances/console in a cell.
package subresource

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"github.com/spf13/pflag"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/apiserver/pkg/authorization/authorizer"
	genericapirequest "k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/apiserver/pkg/registry/rest"
	genericapiserver "k8s.io/apiserver/pkg/server"
	genericfilters "k8s.io/apiserver/pkg/server/filters"
	"k8s.io/klog/v2"

	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	"github.com/ectobase/ectobase/internal/console"
)

// Name of the subresource.
const Name = "console"

const (
	// lifetime of a session. A right that is taken away ends no session, so none may last
	// for long.
	lifetime = time.Hour
	// lookEvery is how often a session looks whether the VM is still where it was.
	lookEvery = 5 * time.Second
)

// LongRunning is the server's check for requests without a time limit.
var LongRunning = genericapirequest.LongRunningRequestCheck(genericfilters.BasicLongRunningRequestCheck(sets.NewString("watch"), sets.NewString(Name)))

// IsRequest reports whether a is for a console.
func IsRequest(a authorizer.Attributes) bool {
	return a.IsResourceRequest() && a.GetSubresource() == Name
}

// AsCreate is a with the verb create: what a request for a console needs, although a web
// socket begins with a GET. Who may read everything may not type into every VM.
func AsCreate(a authorizer.Attributes) authorizer.Attributes { return asCreate{a} }

type asCreate struct{ authorizer.Attributes }

func (asCreate) GetVerb() string  { return "create" }
func (asCreate) IsReadOnly() bool { return false }

// Session is one that is open below this server.
type Session struct {
	Side console.Side
	// Judge gives the end of a session its true reason, or ends one: see console.Relay.
	Judge func(context.Context, *console.End) *console.End
}

// Storage is the subresource. Each request is a session, and one line in the log.
type Storage struct {
	// Kind returns an empty object of the resource that has the console.
	Kind func() runtime.Object
	// Open opens the session of the object name below this server. An error is a refusal: an
	// *console.End, or an error of the API.
	Open func(ctx context.Context, namespace, name string, query url.Values) (*Session, error)
	// Limit is how many sessions this server has at most.
	Limit int
	// Lifetime and LookEvery are lifetime and lookEvery, if they are 0. Tests set them.
	Lifetime, LookEvery time.Duration

	open atomic.Int64
	// stops is closed when the server begins to stop.
	stops <-chan struct{}
}

// AddFlags adds the flag of Limit.
func (s *Storage) AddFlags(fs *pflag.FlagSet) {
	fs.IntVar(&s.Limit, "console-limit", 500, "How many console sessions this server has at most, for each replica. One more is refused.")
}

// APIGroup is the kit's hook (Builder.WithAPIGroupFn) that serves s as resource/console of gv,
// beside what else the group has.
func (s *Storage) APIGroup(gv schema.GroupVersion, resource string) func(*runtime.Scheme, serializer.CodecFactory, *genericapiserver.CompletedConfig) genericapiserver.APIGroupInfo {
	return func(scheme *runtime.Scheme, codecs serializer.CodecFactory, config *genericapiserver.CompletedConfig) genericapiserver.APIGroupInfo {
		s.stops = config.ShutdownInitiatedNotify()
		info := genericapiserver.NewDefaultAPIGroupInfo(gv.Group, scheme, metav1.ParameterCodec, codecs)
		info.VersionedResourcesStorageMap[gv.Version] = map[string]rest.Storage{resource + "/" + Name: s}
		return info
	}
}

var _ rest.Connecter = &Storage{}

func (s *Storage) New() runtime.Object { return s.Kind() }

func (s *Storage) Destroy() {}

func (s *Storage) ConnectMethods() []string { return []string{http.MethodGet} }

func (s *Storage) NewConnectOptions() (runtime.Object, bool, string) { return nil, false, "" }

func (s *Storage) Connect(ctx context.Context, name string, _ runtime.Object, r rest.Responder) (http.Handler, error) {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		namespace := genericapirequest.NamespaceValue(ctx)
		who := "?"
		if u, ok := genericapirequest.UserFrom(ctx); ok {
			who = u.GetName()
		}
		began := time.Now()
		end, err := s.serve(ctx, w, req, namespace, name)
		ended, cause := "the user left", error(nil)
		switch {
		case err != nil:
			ended = "refused: " + err.Error()
			cause = errors.Unwrap(err)
			if e := (*console.End)(nil); errors.As(err, &e) {
				err = e.Refusal()
			}
			r.Error(err)
		case end != nil:
			ended, cause = end.Error(), end.Cause
		}
		klog.InfoS("Console session", "user", who, "vm", klog.KRef(namespace, name), "opened", began.UTC().Format(time.RFC3339),
			"lasted", time.Since(began).Round(time.Millisecond).String(), "ended", ended, "cause", cause)
	}), nil
}

// serve has one session, and returns how it ended. An error is not answered yet.
func (s *Storage) serve(ctx context.Context, w http.ResponseWriter, req *http.Request, namespace, name string) (*console.End, error) {
	// Before anything is opened: a session takes the console over from another one.
	if !websocket.IsWebSocketUpgrade(req) {
		return nil, apierrors.NewBadRequest("a console is a web socket: use ectoctl console")
	}
	if s.open.Add(1) > int64(s.Limit) {
		s.open.Add(-1)
		return nil, console.TooMany()
	}
	defer s.open.Add(-1)
	below, err := s.Open(ctx, namespace, name, req.URL.Query())
	if err != nil {
		return nil, err
	}
	user, err := console.Accept(w, req)
	if err != nil {
		below.Side.Close(nil)
		return &console.End{Reason: runtimev1alpha1.ConsoleUnreachable, Message: "no web socket came about", Cause: err}, nil
	}
	life, every := s.Lifetime, s.LookEvery
	if life == 0 {
		life = lifetime
	}
	if every == 0 {
		every = lookEvery
	}
	ctx, cancel := context.WithTimeoutCause(ctx, life, console.Ended(runtimev1alpha1.ConsoleExpired, "a session lasts an hour at most"))
	defer cancel()
	// A server that stops waits for its requests, and a proxy in front of it for those that
	// it passed on. The user goes on at another replica meanwhile.
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	go func() {
		select {
		case <-s.stops:
			stop(console.Ended(runtimev1alpha1.ConsoleUnreachable, "the API server stops"))
		case <-ctx.Done():
		}
	}()
	return console.Relay(ctx, user, below.Side, every, below.Judge), nil
}
