package channels

import (
	"errors"
	"net"
	"net/textproto"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/dove/smtp"
)

// A mail server that hangs before it was given the mail has not sent it; one
// that hangs after may have.
func TestEmailNotSent(t *testing.T) {
	for name, c := range map[string]struct {
		replies []string
		notSent bool
	}{
		"no greeting":                {nil, true},
		"no answer to the recipient": {[]string{"220 mail", "250 mail", "250 ok"}, true},
		"no answer to the mail":      {[]string{"220 mail", "250 mail", "250 ok", "250 ok", "354 go on"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = listener.Close() }()
			go func() {
				conn, err := listener.Accept()
				if err != nil {
					return
				}
				text := textproto.NewConn(conn)
				for i, reply := range c.replies {
					if i > 0 {
						_, _ = text.ReadLine()
					}
					_ = text.PrintfLine("%s", reply)
				}
				for {
					if _, err := text.ReadLine(); err != nil {
						return
					}
				}
			}()
			mailer, err := smtp.New(smtp.Config{Addr: listener.Addr().String(), Security: smtp.Plaintext, From: "a@example.com", Timeout: 300 * time.Millisecond}, nil)
			if err != nil {
				t.Fatal(err)
			}
			s := &Senders{Apps: AppMap{"a": {Mailer: mailer}}}
			_, err = s.Email(t.Context(), "a", "b@example.com", templates.Content{Subject: "S", Text: "T"}, "1")
			if err == nil || errors.Is(err, notifications.ErrNotSent) != c.notSent || errors.Is(err, notifications.ErrRefused) || !strings.HasPrefix(err.Error(), "smtp: ") {
				t.Errorf("%v", err)
			}
		})
	}
}
