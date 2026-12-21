// Package mailer provides a simple mailer for sending emails.
package mailer

import (
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/smtp"
	"net/textproto"
	"strconv"
	"strings"
	"syscall"
)

type Mailer struct {
	Host     string `json:"host,omitempty"`
	Port     int    `json:"port,omitempty"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
	From     string `json:"from,omitempty"`
	FromName string `json:"from_name,omitempty"`
}

func (m *Mailer) Ready() bool {
	return m.Host != "" && m.Port != 0 && m.Username != "" && m.Password != "" && m.From != ""
}

// SenderAddress returns the configured From address shared by all service
// mail sent by this instance.
func (m *Mailer) SenderAddress() string {
	return m.From
}

// SenderName returns the configured display name shared by service mail, or
// the caller's existing default when the deployment did not set one.
func (m *Mailer) SenderName(fallback string) string {
	if name := strings.TrimSpace(m.FromName); name != "" {
		return name
	}
	return fallback
}

func (m *Mailer) server() string {
	return m.Host + ":" + strconv.Itoa(m.Port)
}

// SendError describes how far one SMTP transaction got before it failed.
// Retryable is true only when the transaction failed before the server accepted
// the message and the failure is a confirmed temporary one (an SMTP 4xx reply
// or a temporary transport error before DATA acceptance). Uncertain is true
// when the message body was transmitted but the final acceptance reply could
// not be read; such an outcome must never be retried because the server may
// already have accepted the message.
type SendError struct {
	Phase     string
	Code      int
	Retryable bool
	Uncertain bool
	Accepted  bool
	Err       error
}

func (e *SendError) Error() string {
	if e == nil {
		return ""
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	return fmt.Sprintf("smtp %s failed", e.Phase)
}

func (e *SendError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// IsRetryable reports whether err is a confirmed temporary failure before the
// server accepted the message, so a later attempt is safe.
func IsRetryable(err error) bool {
	var sendErr *SendError
	return errors.As(err, &sendErr) && sendErr.Retryable
}

// IsUncertain reports whether err left message acceptance unknown. Accepted or
// uncertain sends must never be retried.
func IsUncertain(err error) bool {
	var sendErr *SendError
	return errors.As(err, &sendErr) && sendErr.Uncertain
}

// IsAccepted reports whether the server accepted the message and only a later
// cleanup step failed. It is still a success for delivery decisions while
// callers that returned the old smtp.SendMail error contract keep their error.
func IsAccepted(err error) bool {
	var sendErr *SendError
	return errors.As(err, &sendErr) && sendErr.Accepted
}

func preAcceptanceError(phase string, err error) error {
	sendErr := &SendError{Phase: phase, Err: err}
	var reply *textproto.Error
	if errors.As(err, &reply) {
		sendErr.Code = reply.Code
		sendErr.Retryable = reply.Code >= 400 && reply.Code < 500
		return sendErr
	}
	sendErr.Retryable = isTemporaryTransportError(err)
	return sendErr
}

func isTemporaryTransportError(err error) bool {
	if err == nil {
		return false
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	for _, target := range []error{
		syscall.ECONNREFUSED,
		syscall.ECONNRESET,
		syscall.ECONNABORTED,
		syscall.EPIPE,
		syscall.ETIMEDOUT,
		syscall.EHOSTUNREACH,
		syscall.ENETUNREACH,
	} {
		if errors.Is(err, target) {
			return true
		}
	}
	return false
}

// buildMessage renders the same simple HTML message shape as before while
// keeping the header order deterministic.
func (m *Mailer) buildMessage(msg *Message) string {
	var message strings.Builder
	fmt.Fprintf(&message, "From: %s\r\n", msg.From.String())
	fmt.Fprintf(&message, "To: %s\r\n", msg.To.String())
	fmt.Fprintf(&message, "Subject: %s\r\n", mime.QEncoding.Encode("UTF-8", msg.Subject))
	message.WriteString("MIME-Version: 1.0\r\n")
	message.WriteString("Content-Type: text/html; charset=\"utf-8\"\r\n")
	message.WriteString("Content-Transfer-Encoding: base64\r\n")
	message.WriteString("\r\n")
	message.WriteString(base64.StdEncoding.EncodeToString([]byte(msg.Body)))
	return message.String()
}

// Send performs one SMTP transaction with STARTTLS and password auth when the
// server advertises them. Errors returned by net/smtp are classified by the
// phase where they occurred so callers can distinguish a safe retry from an
// outcome whose acceptance is unknown.
func (m *Mailer) Send(msg *Message) error {
	server := m.server()

	c, err := smtp.Dial(server)
	if err != nil {
		return preAcceptanceError("dial", err)
	}
	defer func() { _ = c.Close() }()

	if err = c.Hello("localhost"); err != nil {
		return preAcceptanceError("hello", err)
	}
	if ok, _ := c.Extension("STARTTLS"); ok {
		if err = c.StartTLS(&tls.Config{ServerName: m.Host}); err != nil {
			return preAcceptanceError("starttls", err)
		}
	}
	if ok, _ := c.Extension("AUTH"); ok {
		if err = c.Auth(smtp.PlainAuth("", m.Username, m.Password, m.Host)); err != nil {
			return preAcceptanceError("auth", err)
		}
	} else {
		return preAcceptanceError("auth", errors.New("smtp: server doesn't support AUTH"))
	}

	if err = c.Mail(m.From); err != nil {
		return preAcceptanceError("mail", err)
	}
	if err = c.Rcpt(msg.To.Address); err != nil {
		return preAcceptanceError("rcpt", err)
	}

	w, err := c.Data()
	if err != nil {
		return preAcceptanceError("data", err)
	}
	if _, err = w.Write([]byte(m.buildMessage(msg))); err != nil {
		// The end-of-data terminator has not been sent, but keep the
		// conservative unknown classification so an ambiguous transport
		// failure can never produce a duplicate summary.
		return &SendError{Phase: "data-write", Uncertain: true, Err: err}
	}
	if err = w.Close(); err != nil {
		var reply *textproto.Error
		if errors.As(err, &reply) {
			if reply.Code >= 400 && reply.Code < 500 {
				return preAcceptanceError("data-close", err)
			}
			return &SendError{Phase: "data-close", Code: reply.Code, Err: err}
		}
		return &SendError{Phase: "data-close", Uncertain: true, Err: err}
	}

	// The server accepted the message with the final 250 reply. Preserve the
	// historical error returned by smtp.SendMail when QUIT fails, but mark the
	// message accepted so reminder delivery never treats it as unknown or
	// retries it.
	if quitErr := c.Quit(); quitErr != nil {
		return &SendError{Phase: "quit", Accepted: true, Err: quitErr}
	}
	return nil
}
