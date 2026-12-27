// SPDX-License-Identifier: AGPL-3.0-only

package notify

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"strings"
	"testing"
)

func TestAttachmentMessageParsesBack(t *testing.T) {
	data := make([]byte, 5000) // spans many base64 lines
	rand.Read(data)
	msg, err := buildAttachmentMessage("findiff@x.local", []string{"a@x.local", "b@x.local"}, "Rapport é", "Hello\nline two", "report 2026.pdf", "application/pdf", data, "BOUNDARY123")
	if err != nil {
		t.Fatal(err)
	}
	m, err := mail.ReadMessage(bytes.NewReader(msg))
	if err != nil {
		t.Fatal(err)
	}
	if m.Header.Get("To") != "a@x.local, b@x.local" {
		t.Fatalf("To: %q", m.Header.Get("To"))
	}
	subj, _ := new(mime.WordDecoder).DecodeHeader(m.Header.Get("Subject"))
	if subj != "Rapport é" {
		t.Fatalf("subject %q", subj)
	}
	_, params, err := mime.ParseMediaType(m.Header.Get("Content-Type"))
	if err != nil || params["boundary"] != "BOUNDARY123" {
		t.Fatalf("content-type: %v %v", params, err)
	}
	mr := multipart.NewReader(m.Body, params["boundary"])
	p1, err := mr.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	text, _ := io.ReadAll(p1)
	if !strings.Contains(string(text), "Hello\r\nline two") {
		t.Fatalf("body %q", text)
	}
	p2, err := mr.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	if p2.FileName() != "report_2026.pdf" {
		t.Fatalf("filename %q", p2.FileName())
	}
	if p2.Header.Get("Content-Transfer-Encoding") != "base64" {
		t.Fatalf("encoding %q", p2.Header.Get("Content-Transfer-Encoding"))
	}
	raw, _ := io.ReadAll(p2)
	for _, line := range strings.Split(string(raw), "\r\n") {
		if len(line) > 76 {
			t.Fatalf("base64 line of %d chars exceeds the 76 limit", len(line))
		}
	}
	got, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(string(raw), "\r\n", ""))
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("attachment differs (len %d vs %d) err %v", len(got), len(data), err)
	}
}

func TestAttachmentRefusesHeaderInjection(t *testing.T) {
	for _, tc := range []struct{ from, subj, ctype string }{
		{"a@x\r\nBcc: evil@x", "s", "application/pdf"},
		{"a@x", "hi\r\nBcc: evil@x", "application/pdf"},
		{"a@x", "s", "application/pdf\r\nX: y"},
	} {
		if _, err := buildAttachmentMessage(tc.from, []string{"b@x"}, tc.subj, "b", "f.pdf", tc.ctype, nil, "B"); err == nil {
			t.Errorf("%+v accepted", tc)
		}
	}
	if _, err := buildAttachmentMessage("a@x", []string{"b@x\r\nBcc: evil@x"}, "s", "b", "f.pdf", "application/pdf", nil, "B"); err == nil {
		t.Error("recipient with a line break accepted")
	}
	if got := safeFilename("../../etc/passwd\r\n.pdf"); strings.ContainsAny(got, "/\r\n") {
		t.Errorf("filename %q", got)
	}
}
