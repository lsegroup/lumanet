// SPDX-License-Identifier: Apache-2.0

package auth

import "errors"

// ErrRejected means a server rejected the credentials. Every failed attempt is
// a real LDAP bind (ppolicy locks the account after 10), so callers must stop
// at the first one and never retry.
var ErrRejected = errors.New("authentication failed")

// IsRejected reports whether err is (or wraps) ErrRejected. It never panics:
// go-webdav can return an error list that holds a nil pointer, and errors.Is
// crashes on it.
func IsRejected(err error) (rejected bool) {
	defer func() {
		if recover() != nil {
			rejected = false
		}
	}()
	return errors.Is(err, ErrRejected)
}

// Readable returns err unchanged if it can be printed, otherwise a plain
// message (same go-webdav problem: printing such an error crashes).
func Readable(err error) (out error) {
	if err == nil {
		return nil
	}
	defer func() {
		if recover() != nil {
			out = errors.New("the server sent an answer that could not be read (for example a deleted item)")
		}
	}()
	_ = err.Error()
	return err
}
