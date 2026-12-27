// SPDX-License-Identifier: AGPL-3.0-only

package ai

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/ledongthuc/pdf"

	"github.com/networkini/findiff/backend/internal/store"
)

const (
	SettingsKeyMaxUploadMB   = "ai_max_upload_mb"
	SettingsKeyChatRetention = "ai_chat_retention_days"
	DefaultMaxUploadMB       = 100
	DefaultChatRetentionDays = 30
	// maxPromptChars bounds how much of an attachment's text actually
	// reaches the model, independent of the upload size limit — a 100MB
	// upload is fine to store, but feeding all of it into a prompt would
	// blow past any model's context window (and cost, for a paid API).
	maxPromptChars = 200_000
)

// MaxUploadBytes reads the configurable upload size cap (default 100MB).
func (svc *Service) MaxUploadBytes(ctx context.Context) (int64, error) {
	raw, ok, err := svc.store.GetSetting(ctx, SettingsKeyMaxUploadMB)
	if err != nil {
		return 0, err
	}
	mb := DefaultMaxUploadMB
	if ok && raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 {
			mb = v
		}
	}
	return int64(mb) * 1024 * 1024, nil
}

// ChatRetentionDays reads the configurable conversation/attachment
// retention window (default 30 days) — see internal/retention/ai_retention.go.
func (svc *Service) ChatRetentionDays(ctx context.Context) (int, error) {
	raw, ok, err := svc.store.GetSetting(ctx, SettingsKeyChatRetention)
	if err != nil {
		return 0, err
	}
	if !ok || raw == "" {
		return DefaultChatRetentionDays, nil
	}
	days, err := strconv.Atoi(raw)
	if err != nil || days <= 0 {
		return DefaultChatRetentionDays, nil
	}
	return days, nil
}

// SaveAttachment streams r to disk under uploadsDir (named by a fresh id so
// two uploads with the same filename can never collide) and records it.
// The caller is responsible for enforcing MaxUploadBytes on r before
// calling this (e.g. http.MaxBytesReader) — this is where the file actually
// lands, not where the size policy is decided.
func (svc *Service) SaveAttachment(ctx context.Context, conversationID, messageID, filename, contentType string, r io.Reader) (store.AIAttachment, error) {
	id := store.NewID()
	safeName := sanitizeFilename(filename)
	path := filepath.Join(svc.uploadsDir, id+"_"+safeName)

	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return store.AIAttachment{}, fmt.Errorf("creating attachment file: %w", err)
	}
	defer f.Close()

	size, err := io.Copy(f, r)
	if err != nil {
		os.Remove(path)
		return store.AIAttachment{}, fmt.Errorf("writing attachment file: %w", err)
	}

	var msgID *string
	if messageID != "" {
		msgID = &messageID
	}
	attachment := store.AIAttachment{
		ID: id, ConversationID: conversationID, MessageID: msgID,
		Filename: filename, ContentType: contentType, SizeBytes: size, StoragePath: path,
	}
	if err := svc.store.InsertAIAttachment(ctx, &attachment); err != nil {
		os.Remove(path)
		return store.AIAttachment{}, err
	}
	return attachment, nil
}

// ReadAttachmentForPrompt returns text to fold into the chat prompt for one
// attachment: the file's own content (truncated with a clear note if it
// exceeds maxPromptChars) when it's text or a PDF, or a short description
// when it's neither — a spreadsheet export or a screenshot's bytes aren't
// something a text-only prompt can usefully include, but the file staying
// attached to the conversation for the user's own reference is still
// valuable, so upload isn't refused for it.
func (svc *Service) ReadAttachmentForPrompt(a store.AIAttachment) (string, error) {
	if isPDF(a.Filename, a.ContentType) {
		return readPDFForPrompt(a)
	}
	if !looksTextual(a.Filename, a.ContentType) {
		return fmt.Sprintf("[Attached file %q (%s, %d bytes) — binary/non-text, content not included]", a.Filename, a.ContentType, a.SizeBytes), nil
	}

	f, err := os.Open(a.StoragePath)
	if err != nil {
		return "", fmt.Errorf("opening attachment %s: %w", a.Filename, err)
	}
	defer f.Close()

	buf := make([]byte, maxPromptChars+1)
	n, err := io.ReadFull(f, buf)
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return "", fmt.Errorf("reading attachment %s: %w", a.Filename, err)
	}
	content := buf[:n]
	if !utf8.Valid(content) {
		return fmt.Sprintf("[Attached file %q (%s, %d bytes) — not valid UTF-8 text, content not included]", a.Filename, a.ContentType, a.SizeBytes), nil
	}

	truncated := n > maxPromptChars
	text := string(content)
	if truncated {
		text = string(content[:maxPromptChars])
	}

	var b strings.Builder
	fmt.Fprintf(&b, "[Attached file %q]\n%s", a.Filename, text)
	if truncated {
		fmt.Fprintf(&b, "\n[... truncated, showing first %d of %d bytes ...]", maxPromptChars, a.SizeBytes)
	}
	return b.String(), nil
}

// DeleteAttachmentFile removes the underlying file — used by the retention
// job when a conversation ages out. Missing files (already cleaned up, or
// never fully written) are not an error.
func (svc *Service) DeleteAttachmentFile(a store.AIAttachment) error {
	if err := os.Remove(a.StoragePath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("deleting attachment file %s: %w", a.StoragePath, err)
	}
	return nil
}

// IsAttachmentReadable reports whether ReadAttachmentForPrompt will
// actually include this file's content for the AI, or just its
// name/size/type — the API surfaces this per attachment so the frontend
// can tell the user honestly, instead of a file silently going unused
// with no visible explanation.
func IsAttachmentReadable(filename, contentType string) bool {
	return isPDF(filename, contentType) || looksTextual(filename, contentType)
}

func isPDF(filename, contentType string) bool {
	return contentType == "application/pdf" || strings.EqualFold(filepath.Ext(filename), ".pdf")
}

// readPDFForPrompt extracts plain text via ledongthuc/pdf (pure Go, no
// CGO — consistent with every database driver this project already uses).
// A scanned/image-only PDF has no extractable text layer; that surfaces as
// an empty result here, reported honestly rather than silently.
func readPDFForPrompt(a store.AIAttachment) (string, error) {
	f, r, err := pdf.Open(a.StoragePath)
	if err != nil {
		return fmt.Sprintf("[Attached file %q (%s, %d bytes) — could not be parsed as PDF, content not included]", a.Filename, a.ContentType, a.SizeBytes), nil
	}
	defer f.Close()

	textReader, err := r.GetPlainText()
	if err != nil {
		return fmt.Sprintf("[Attached file %q (%s, %d bytes) — could not extract text from PDF, content not included]", a.Filename, a.ContentType, a.SizeBytes), nil
	}

	buf := make([]byte, maxPromptChars+1)
	n, err := io.ReadFull(textReader, buf)
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return "", fmt.Errorf("reading extracted PDF text for %s: %w", a.Filename, err)
	}
	content := string(buf[:n])
	truncated := n > maxPromptChars
	if truncated {
		content = content[:maxPromptChars]
	}

	if strings.TrimSpace(content) == "" {
		return fmt.Sprintf("[Attached file %q (%s, %d bytes) — PDF has no extractable text (likely scanned/image-only), content not included]", a.Filename, a.ContentType, a.SizeBytes), nil
	}

	var b strings.Builder
	fmt.Fprintf(&b, "[Attached PDF %q, extracted text]\n%s", a.Filename, content)
	if truncated {
		fmt.Fprintf(&b, "\n[... truncated, showing first %d characters ...]", maxPromptChars)
	}
	return b.String(), nil
}

func looksTextual(filename, contentType string) bool {
	if strings.HasPrefix(contentType, "text/") {
		return true
	}
	switch contentType {
	case "application/json", "application/xml", "application/x-yaml", "application/sql":
		return true
	}
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".txt", ".csv", ".tsv", ".json", ".log", ".sql", ".md", ".yaml", ".yml", ".xml", ".ini", ".conf", ".env":
		return true
	}
	return false
}

// sanitizeFilename strips path separators so a crafted filename can't
// escape uploadsDir (e.g. "../../etc/passwd") — the file is always created
// directly inside uploadsDir regardless of what the client sends.
func sanitizeFilename(name string) string {
	name = filepath.Base(name)
	if name == "" || name == "." || name == string(filepath.Separator) {
		return "upload"
	}
	return name
}
