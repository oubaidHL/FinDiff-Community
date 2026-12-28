// SPDX-License-Identifier: AGPL-3.0-only

package notify

import (
	"bufio"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/networkini/findiff/backend/internal/store"
)

func TestPayloadShowsEmptyValuesAsNULL(t *testing.T) {
	p := BuildPayload(store.DiffEvent{ChangeType: "UPDATE", OldValuesJSON: `{"cap":"\u0000NULL\u0000"}`, NewValuesJSON: `{"cap":"5"}`}, "PROD", "Rates", nil)
	if len(p.Changes) != 1 || p.Changes[0].OldValue != "NULL" || p.Changes[0].NewValue != "5" {
		t.Errorf("%+v", p.Changes)
	}
}

func smtpChannel(t *testing.T, serve func(net.Conn)) ChannelConfig {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		c, err := l.Accept()
		if err == nil {
			serve(c)
		}
	}()
	return ChannelConfig{Name: "mail", Type: "smtp", SMTPHost: "127.0.0.1", SMTPPort: l.Addr().(*net.TCPAddr).Port, SMTPFrom: "findiff@example.test", SMTPTo: []string{"ops@example.test"}}
}

// readMail answers like a mail server and passes on the message it is given.
func readMail(got chan<- string) func(net.Conn) {
	return func(c net.Conn) {
		defer c.Close()
		r := bufio.NewReader(c)
		c.Write([]byte("220 test\r\n"))
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			switch {
			case strings.HasPrefix(line, "DATA"):
				c.Write([]byte("354 go\r\n"))
				var msg strings.Builder
				for line != ".\r\n" {
					if line, err = r.ReadString('\n'); err != nil {
						return
					}
					msg.WriteString(line)
				}
				got <- msg.String()
				c.Write([]byte("250 ok\r\n"))
			case strings.HasPrefix(line, "QUIT"):
				c.Write([]byte("221 bye\r\n"))
				return
			default:
				c.Write([]byte("250 ok\r\n"))
			}
		}
	}
}

func TestMailSubjectWithAccentsIsEncoded(t *testing.T) {
	got := make(chan string, 1)
	ch := smtpChannel(t, readMail(got))
	if err := (&Dispatcher{}).smtpDeliver(ch, ch.SMTPTo, "FinDiff: Taux d'intérêt", "Modifié"); err != nil {
		t.Fatal(err)
	}
	msg := <-got
	head, body, _ := strings.Cut(msg, "\r\n\r\n")
	for _, r := range head {
		if r > 126 {
			t.Fatalf("header with raw accents:\n%s", head)
		}
	}
	if !strings.Contains(head, "Subject: =?utf-8?q?") || !strings.Contains(body, "Modifié") {
		t.Errorf("message:\n%s", msg)
	}
}

func TestALineBreakInALabelDoesNotStopTheMail(t *testing.T) {
	got := make(chan string, 1)
	ch := smtpChannel(t, readMail(got))
	p := Payload{Environment: "PROD", TableLabel: "Rates\r\nBcc: other@elsewhere.example", ChangeType: "UPDATE"}
	if err := (&Dispatcher{}).sendSMTP(ch, []Payload{p}); err != nil {
		t.Fatal(err)
	}
	head, _, _ := strings.Cut(<-got, "\r\n\r\n")
	if strings.Contains(head, "\nBcc:") || !strings.Contains(head, "Rates") {
		t.Errorf("header:\n%s", head)
	}
}

func TestSilentMailServerDoesNotBlockForever(t *testing.T) {
	old := smtpTimeout
	smtpTimeout = 200 * time.Millisecond
	defer func() { smtpTimeout = old }()
	stop := make(chan struct{})
	defer close(stop)
	ch := smtpChannel(t, func(c net.Conn) { <-stop; c.Close() })
	done := make(chan error, 1)
	go func() { done <- (&Dispatcher{}).smtpDeliver(ch, ch.SMTPTo, "s", "b") }()
	select {
	case err := <-done:
		if err == nil {
			t.Error("want an error")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("still waiting for a mail server that says nothing")
	}
}
