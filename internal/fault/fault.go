// Package fault sorts errors by what the user can do about them. An error gets
// its cause where it is made, because only there is it clear what went wrong.
package fault

import (
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"syscall"
)

// Cause is what went wrong, in a word the window can turn into advice.
type Cause string

const (
	Network     Cause = "network"     // the internet or a server did not answer, or a download stopped
	Disk        Cause = "disk"        // the drive is full
	Fingerprint Cause = "fingerprint" // a downloaded file is not the expected one
	Permission  Cause = "permission"  // this user may not use a file or a device
	Tools       Cause = "tools"       // a program that a build needs is missing
	Engine      Cause = "engine"      // an engine's files are in place, but it does not work here
)

// Error is an error with its cause, and a sentence for the user when the usual
// one for the cause would say too little.
type Error struct {
	Cause Cause
	Plain string
	Err   error
}

func (e *Error) Error() string { return e.Err.Error() }
func (e *Error) Unwrap() error { return e.Err }

// New gives an error its cause. A nil error stays nil.
func New(c Cause, err error) error {
	if err == nil {
		return nil
	}
	return &Error{Cause: c, Err: err}
}

// Newf makes an error with a cause.
func Newf(c Cause, format string, a ...any) error { return New(c, fmt.Errorf(format, a...)) }

// Say gives an error its cause and the sentence the user sees.
func Say(c Cause, plain string, err error) error {
	if err == nil {
		return nil
	}
	return &Error{Cause: c, Plain: plain, Err: err}
}

// Or gives an error a cause unless it already has one.
func Or(err error, c Cause) error {
	if err == nil || Of(err) != "" {
		return err
	}
	return New(c, err)
}

// Sort gives an error the cause that the system's own error shows, if any.
func Sort(err error) error {
	if c := Of(err); c != "" {
		var f *Error
		if !errors.As(err, &f) {
			return New(c, err)
		}
	}
	return err
}

// Of is the cause of an error: the one it was given, else one read from the
// system's error or from a program's words. Empty when nothing is known.
func Of(err error) Cause {
	if err == nil {
		return ""
	}
	var f *Error
	if errors.As(err, &f) {
		return f.Cause
	}
	switch {
	case errors.Is(err, syscall.ENOSPC), errors.Is(err, syscall.EDQUOT):
		return Disk
	case errors.Is(err, os.ErrPermission), errors.Is(err, syscall.EROFS):
		return Permission
	}
	var n net.Error
	if errors.As(err, &n) {
		return Network
	}
	return FromText(err.Error())
}

// FromText guesses the cause from what a program printed, for programs that
// say it only in words. Empty when the words do not tell.
func FromText(text string) Cause {
	t := strings.ToLower(text)
	switch {
	case strings.Contains(t, "no space left"), strings.Contains(t, "disk quota exceeded"):
		return Disk
	case strings.Contains(t, "permission denied"), strings.Contains(t, "operation not permitted"):
		return Permission
	case strings.Contains(t, "could not resolve host"), strings.Contains(t, "temporary failure in name resolution"),
		strings.Contains(t, "connection refused"), strings.Contains(t, "connection reset"), strings.Contains(t, "network is unreachable"),
		strings.Contains(t, "connection timed out"), strings.Contains(t, "failed to download"), strings.Contains(t, "failed to fetch"):
		return Network
	}
	return ""
}

// PlainOf is the sentence that was given for the user where the error was made.
func PlainOf(err error) string {
	var f *Error
	if errors.As(err, &f) {
		return f.Plain
	}
	return ""
}
