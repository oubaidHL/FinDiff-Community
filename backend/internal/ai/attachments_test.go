// SPDX-License-Identifier: AGPL-3.0-only

//go:build !windows

package ai

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/networkini/findiff/backend/internal/store"
)

func TestAttachmentsAreReadableByTheirOwnerOnly(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	svc := NewService(st, nil, t.TempDir())
	ctx := context.Background()
	conv, err := st.CreateAIConversation(ctx, "", "c", nil)
	if err != nil {
		t.Fatal(err)
	}
	a, err := svc.SaveAttachment(ctx, conv, "", "notes.txt", "text/plain", strings.NewReader("x"))
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(a.StoragePath); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("%v %v", fi.Mode(), err)
	}
}
