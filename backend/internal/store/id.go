// SPDX-License-Identifier: AGPL-3.0-only

package store

import "github.com/google/uuid"

func NewID() string {
	return uuid.NewString()
}

// NewOrderedID is a NewID that sorts by its time. New rows then go to one place in the index instead of
// all over it, which is several times faster in a large store.
func NewOrderedID() string {
	if id, err := uuid.NewV7(); err == nil {
		return id.String()
	}
	return NewID()
}
