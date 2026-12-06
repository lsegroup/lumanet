// SPDX-License-Identifier: Apache-2.0

package auth

import "errors"

// ErrRejected means a server rejected the credentials. Every failed attempt is
// a real LDAP bind (ppolicy locks the account after 10), so callers must stop
// at the first one and never retry.
var ErrRejected = errors.New("authentication failed")
