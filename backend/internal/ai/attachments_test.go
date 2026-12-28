// SPDX-License-Identifier: AGPL-3.0-only

//go:build !windows

package ai

import (
	"context"
	"os"
	"path/filepath"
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

func TestAttachmentNameIsNeverPartOfThePath(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	uploads := t.TempDir()
	svc := NewService(st, nil, uploads)
	ctx := context.Background()
	conv, err := st.CreateAIConversation(ctx, "", "c", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"notes.txt", "../../notes.txt", "/etc/notes.txt", "..", strings.Repeat("long", 70) + ".txt"} {
		a, err := svc.SaveAttachment(ctx, conv, "", name, "text/plain", strings.NewReader("hello"))
		if err != nil {
			t.Errorf("%.40q: %v", name, err)
			continue
		}
		if a.StoragePath != filepath.Join(uploads, a.ID) || a.Filename != name {
			t.Errorf("%.40q is stored at %s as %.40q", name, a.StoragePath, a.Filename)
		}
		if text, err := svc.ReadAttachmentForPrompt(a); err != nil || !strings.HasSuffix(text, "hello") {
			t.Errorf("%.40q: reading it back: %q %v", name, text, err)
		}
	}
}
