// SPDX-License-Identifier: AGPL-3.0-only

package common

import "time"

// SetSignInLimit shortens the limit for a test and returns how to set it back.
func SetSignInLimit(d time.Duration) (restore func()) {
	old := signInLimit
	signInLimit = d
	return func() { signInLimit = old }
}
