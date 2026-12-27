// SPDX-License-Identifier: AGPL-3.0-only

package notify

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"net/mail"
	"net/smtp"
	"strings"
)

// safeFilename keeps an attachment name to plain characters, so it can never
// carry a header break or a path.
func safeFilename(name string) string {
	out := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, name)
	if out == "" || out == "." || out == ".." {
		return "attachment"
	}
	return out
}

// buildAttachmentMessage renders a multipart/mixed message: a UTF-8 text body
// and one base64 attachment.
func buildAttachmentMessage(from string, to []string, subject, body, filename, contentType string, data []byte, boundary string) ([]byte, error) {
	for _, v := range append([]string{from, subject, contentType}, to...) {
		if strings.ContainsAny(v, "\r\n") {
			return nil, errors.New("refusing to send mail with a line break in a header")
		}
	}
	filename = safeFilename(filename)
	var b bytes.Buffer
	fmt.Fprintf(&b, "From: %s\r\n", from)
	fmt.Fprintf(&b, "To: %s\r\n", strings.Join(to, ", "))
	fmt.Fprintf(&b, "Subject: %s\r\n", mime.QEncoding.Encode("utf-8", subject))
	b.WriteString("MIME-Version: 1.0\r\n")
	fmt.Fprintf(&b, "Content-Type: multipart/mixed; boundary=%q\r\n\r\n", boundary)

	fmt.Fprintf(&b, "--%s\r\n", boundary)
	b.WriteString("Content-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\n")
	b.WriteString(strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\n", "\r\n"))
	b.WriteString("\r\n")

	fmt.Fprintf(&b, "--%s\r\n", boundary)
	fmt.Fprintf(&b, "Content-Type: %s; name=%q\r\n", contentType, filename)
	b.WriteString("Content-Transfer-Encoding: base64\r\n")
	fmt.Fprintf(&b, "Content-Disposition: attachment; filename=%q\r\n\r\n", filename)
	enc := base64.StdEncoding.EncodeToString(data)
	for len(enc) > 76 {
		b.WriteString(enc[:76] + "\r\n")
		enc = enc[76:]
	}
	b.WriteString(enc + "\r\n")
	fmt.Fprintf(&b, "--%s--\r\n", boundary)
	return b.Bytes(), nil
}

// SendMailWithAttachment emails one attachment to several recipients through
// the first enabled SMTP channel.
func (d *Dispatcher) SendMailWithAttachment(ctx context.Context, to []string, subject, body, filename, contentType string, data []byte) error {
	if len(to) == 0 {
		return errors.New("no recipients")
	}
	addrs := make([]string, 0, len(to))
	for _, t := range to {
		a, err := mail.ParseAddress(t)
		if err != nil {
			return fmt.Errorf("invalid email address %q: %w", t, err)
		}
		addrs = append(addrs, a.Address)
	}
	ch, err := d.firstMailChannel(ctx)
	if err != nil {
		return err
	}
	if ch == nil {
		return errors.New("no enabled SMTP channel is configured (Settings → Notification channels)")
	}
	raw := make([]byte, 12)
	_, _ = rand.Read(raw)
	msg, err := buildAttachmentMessage(ch.SMTPFrom, addrs, subject, body, filename, contentType, data, "fd-"+hex.EncodeToString(raw))
	if err != nil {
		return err
	}
	password := ""
	if ch.SMTPPasswordEncrypted != "" {
		if password, err = d.box.Decrypt(ch.SMTPPasswordEncrypted); err != nil {
			return fmt.Errorf("decrypting smtp password: %w", err)
		}
	}
	var auth smtp.Auth
	if ch.SMTPUsername != "" {
		auth = smtp.PlainAuth("", ch.SMTPUsername, password, ch.SMTPHost)
	}
	addr := fmt.Sprintf("%s:%d", ch.SMTPHost, ch.SMTPPort)
	if err := sendMail(addr, auth, ch.SMTPFrom, addrs, msg); err != nil {
		return fmt.Errorf("sending mail via %s: %w", addr, err)
	}
	return nil
}
