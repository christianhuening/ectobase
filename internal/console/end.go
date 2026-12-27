// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package console

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
)

// End is how a session ended, or why none was opened. The user sees the reason and the
// message, which names no address. Cause is for the log.
type End struct {
	Reason  runtimev1alpha1.ConsoleReason
	Message string
	Cause   error
}

func (e *End) Error() string { return string(e.Reason) + ": " + e.Message }

func (e *End) Unwrap() error { return e.Cause }

// Ended is an End with a message.
func Ended(reason runtimev1alpha1.ConsoleReason, format string, args ...any) *End {
	return &End{Reason: reason, Message: fmt.Sprintf(format, args...)}
}

// codes are the HTTP statuses of a refused request.
var codes = map[runtimev1alpha1.ConsoleReason]int32{
	runtimev1alpha1.ConsoleNotRunning:  http.StatusConflict,
	runtimev1alpha1.ConsoleMoved:       http.StatusConflict,
	runtimev1alpha1.ConsoleTakenOver:   http.StatusConflict,
	runtimev1alpha1.ConsoleDeleted:     http.StatusConflict,
	runtimev1alpha1.ConsoleUnreachable: http.StatusServiceUnavailable,
	// Not 501: a proxy in between may take that for the whole server.
	runtimev1alpha1.ConsoleUnsupported: http.StatusUnprocessableEntity,
}

// maxRefusal is what a refusal says at most: a web socket's client sees only the first KiB
// of the answer.
const maxRefusal = 600

// Refusal is e as the error of an API: no session is opened.
func (e *End) Refusal() error {
	return &apierrors.StatusError{ErrStatus: metav1.Status{Status: metav1.StatusFailure, Code: codes[e.Reason],
		Reason: metav1.StatusReason(e.Reason), Message: cut(e.Message, maxRefusal)}}
}

// TooMany refuses a session because the server has as many as it takes.
func TooMany() error { return apierrors.NewTooManyRequests("too many consoles", 5) }

// Below is what the caller of part (the cell, the host) says to err, with which part refused
// a session or did not answer: part's own reason, or that part cannot be reached.
func Below(part string, err error) error {
	var status *apierrors.StatusError
	if errors.As(err, &status) {
		s := status.ErrStatus
		if _, ours := codes[runtimev1alpha1.ConsoleReason(s.Reason)]; ours {
			return (&End{Reason: runtimev1alpha1.ConsoleReason(s.Reason), Message: s.Message, Cause: err})
		}
		if apierrors.IsTooManyRequests(err) {
			return TooMany()
		}
		return &End{Reason: runtimev1alpha1.ConsoleUnreachable, Message: "the " + part + " refuses consoles from here: its administrator finds the reason in the log", Cause: err}
	}
	return &End{Reason: runtimev1alpha1.ConsoleUnreachable, Message: "the " + part + " cannot be reached", Cause: err}
}

// WriteRefusal answers w with err, a refusal.
func WriteRefusal(w http.ResponseWriter, err error) {
	if end := (*End)(nil); errors.As(err, &end) {
		err = end.Refusal()
	}
	s := apierrors.NewInternalError(errors.New("the console failed")).Status()
	if status := (*apierrors.StatusError)(nil); errors.As(err, &status) {
		s = status.ErrStatus
	}
	s.TypeMeta = metav1.TypeMeta{APIVersion: "v1", Kind: "Status"}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(int(s.Code))
	_ = json.NewEncoder(w).Encode(s)
}

// cut is s, with at most n bytes of it, and no rune cut in two.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}
