// SPDX-License-Identifier: AGPL-3.0-only

package sso

import "golang.org/x/crypto/bcrypt"

func tryPassword(hash, guess string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(guess)) == nil
}
