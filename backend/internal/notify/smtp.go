// SPDX-License-Identifier: AGPL-3.0-only

package notify

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"strings"
	"time"
)

func (d *Dispatcher) sendSMTP(ch ChannelConfig, payloads []Payload) error {
	payload := payloads[0]
	if len(ch.SMTPTo) == 0 {
		return fmt.Errorf("smtp channel %q has no recipients configured", ch.Name)
	}

	// A label or a table name can hold a line break. It must not end up in a header, and it must not
	// keep the alert from being sent either.
	subject := strings.Join(strings.Fields(fmt.Sprintf("FinDiff: %s in %s", batchTitle(payloads), payload.Environment)), " ")
	return d.smtpDeliver(ch, ch.SMTPTo, subject, formatBatch(payloads))
}

// smtpDeliver sends one plain-text message through the channel's server.
func (d *Dispatcher) smtpDeliver(ch ChannelConfig, to []string, subject, body string) error {
	password := ""
	if ch.SMTPPasswordEncrypted != "" {
		decrypted, err := d.box.Decrypt(ch.SMTPPasswordEncrypted)
		if err != nil {
			return fmt.Errorf("decrypting smtp password: %w", err)
		}
		password = decrypted
	}
	// Header values must never contain line breaks, or a crafted address/subject could inject headers.
	for _, v := range append([]string{subject, ch.SMTPFrom}, to...) {
		if strings.ContainsAny(v, "\r\n") {
			return errors.New("refusing to send mail with a line break in a header")
		}
	}

	var msg strings.Builder
	fmt.Fprintf(&msg, "From: %s\r\n", ch.SMTPFrom)
	fmt.Fprintf(&msg, "To: %s\r\n", strings.Join(to, ", "))
	fmt.Fprintf(&msg, "Subject: %s\r\n", mime.QEncoding.Encode("utf-8", subject))
	msg.WriteString("MIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\n")
	msg.WriteString(body)

	addr := fmt.Sprintf("%s:%d", ch.SMTPHost, ch.SMTPPort)
	var auth smtp.Auth
	if ch.SMTPUsername != "" {
		auth = smtp.PlainAuth("", ch.SMTPUsername, password, ch.SMTPHost)
	}
	if err := sendMail(addr, auth, ch.SMTPFrom, to, []byte(msg.String())); err != nil {
		return fmt.Errorf("sending mail via %s: %w", addr, err)
	}
	return nil
}

// smtpTimeout bounds one whole delivery. A scan waits for its alerts, so a mail server that
// accepts the connection and then says nothing must not stop the scans.
var smtpTimeout = time.Minute

// sendMail does what smtp.SendMail does, with a time limit.
func sendMail(addr string, auth smtp.Auth, from string, to []string, msg []byte) error {
	conn, err := net.DialTimeout("tcp", addr, min(smtpTimeout, 15*time.Second))
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(smtpTimeout)); err != nil {
		return err
	}
	host, _, _ := net.SplitHostPort(addr)
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		return err
	}
	defer c.Close()
	if ok, _ := c.Extension("STARTTLS"); ok {
		if err := c.StartTLS(&tls.Config{ServerName: host}); err != nil {
			return err
		}
	}
	if auth != nil {
		if ok, _ := c.Extension("AUTH"); !ok {
			return errors.New("the mail server does not offer sign-in")
		}
		if err := c.Auth(auth); err != nil {
			return err
		}
	}
	if err := c.Mail(from); err != nil {
		return err
	}
	for _, rcpt := range to {
		if err := c.Rcpt(rcpt); err != nil {
			return err
		}
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(msg); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}

func (d *Dispatcher) firstMailChannel(ctx context.Context) (*ChannelConfig, error) {
	channels, err := d.LoadChannels(ctx)
	if err != nil {
		return nil, err
	}
	for i := range channels {
		if channels[i].Type == "smtp" && channels[i].Enabled && channels[i].SMTPHost != "" && channels[i].SMTPFrom != "" {
			return &channels[i], nil
		}
	}
	return nil, nil
}

// HasMail reports whether an enabled SMTP channel is configured.
func (d *Dispatcher) HasMail(ctx context.Context) bool {
	ch, err := d.firstMailChannel(ctx)
	return err == nil && ch != nil
}

// SendDirectMail sends a one-off message to a single address through the first
// enabled SMTP channel (not that channel's alert recipients).
func (d *Dispatcher) SendDirectMail(ctx context.Context, to, subject, body string) error {
	addr, err := mail.ParseAddress(to)
	if err != nil {
		return fmt.Errorf("invalid email address: %w", err)
	}
	ch, err := d.firstMailChannel(ctx)
	if err != nil {
		return err
	}
	if ch == nil {
		return errors.New("no enabled SMTP channel is configured (Settings → Notification channels)")
	}
	return d.smtpDeliver(*ch, []string{addr.Address}, subject, body)
}
