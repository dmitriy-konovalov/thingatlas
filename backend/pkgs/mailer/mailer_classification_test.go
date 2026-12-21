package mailer

import (
	"bufio"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeSMTPMode string

const (
	smtpModeSuccess      fakeSMTPMode = "success"
	smtpModeTempRcpt     fakeSMTPMode = "temp_rcpt"
	smtpModePermMail     fakeSMTPMode = "perm_mail"
	smtpModeUncertain    fakeSMTPMode = "uncertain_close"
	smtpModeTempDataDone fakeSMTPMode = "temp_data_done"
	smtpModeQuitClose    fakeSMTPMode = "quit_close"
)

type fakeSMTPServer struct {
	listener net.Listener
	mode     fakeSMTPMode
	mu       sync.Mutex
	messages []string
	from     string
	to       string
}

func startFakeSMTPServer(t *testing.T, mode fakeSMTPMode) *fakeSMTPServer {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	server := &fakeSMTPServer{listener: listener, mode: mode}
	go server.serve()
	t.Cleanup(func() { _ = listener.Close() })
	return server
}

func (s *fakeSMTPServer) port() int {
	return s.listener.Addr().(*net.TCPAddr).Port
}

func (s *fakeSMTPServer) serve() {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		go s.handle(conn)
	}
}

func (s *fakeSMTPServer) handle(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	reader := bufio.NewReader(conn)
	write := func(line string) {
		_, _ = fmt.Fprintf(conn, "%s\r\n", line)
	}
	write("220 localhost fake smtp")
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		upper := strings.ToUpper(line)
		switch {
		case strings.HasPrefix(upper, "EHLO"):
			write("250-localhost")
			write("250 AUTH PLAIN")
		case strings.HasPrefix(upper, "HELO"):
			write("250 localhost")
		case strings.HasPrefix(upper, "AUTH PLAIN"):
			write("235 2.7.0 auth ok")
		case strings.HasPrefix(upper, "MAIL FROM:"):
			if s.mode == smtpModePermMail {
				write("550 5.1.0 sender rejected")
				continue
			}
			s.mu.Lock()
			s.from = strings.TrimSpace(strings.TrimPrefix(line, "MAIL FROM:"))
			s.mu.Unlock()
			write("250 2.1.0 ok")
		case strings.HasPrefix(upper, "RCPT TO:"):
			if s.mode == smtpModeTempRcpt {
				write("451 4.3.0 temporary recipient failure")
				continue
			}
			s.mu.Lock()
			s.to = strings.TrimSpace(strings.TrimPrefix(line, "RCPT TO:"))
			s.mu.Unlock()
			write("250 2.1.5 ok")
		case upper == "DATA":
			write("354 end data with <CR><LF>.<CR><LF>")
			var body strings.Builder
			for {
				dataLine, err := reader.ReadString('\n')
				if err != nil {
					return
				}
				if strings.TrimRight(dataLine, "\r\n") == "." {
					break
				}
				body.WriteString(dataLine)
			}
			switch s.mode {
			case smtpModeUncertain:
				// The server received the whole message but the final
				// acceptance reply is lost. Callers cannot know acceptance.
				return
			case smtpModeTempDataDone:
				write("451 4.3.0 temporary failure after data")
				continue
			default:
				s.mu.Lock()
				s.messages = append(s.messages, body.String())
				s.mu.Unlock()
				write("250 2.0.0 queued")
			}
		case upper == "QUIT":
			if s.mode == smtpModeQuitClose {
				return
			}
			write("221 bye")
			return
		default:
			write("250 ok")
		}
	}
}

func (s *fakeSMTPServer) snapshot() (from, to string, messages []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.from, s.to, append([]string(nil), s.messages...)
}

func testMessage() *Message {
	return NewMessageBuilder().
		SetFrom("ThingAtlas", "sender@example.test").
		SetTo("", "owner@example.test").
		SetSubject("Maintenance").
		SetBody("<p>2016-12-20</p>").
		Build()
}

func testMailerFor(server *fakeSMTPServer) *Mailer {
	return &Mailer{
		Host:     "127.0.0.1",
		Port:     server.port(),
		Username: "smtp-user",
		Password: "smtp-password",
		From:     "sender@example.test",
	}
}

func TestMailerSendSuccessUsesConfiguredSenderAndRecipient(t *testing.T) {
	server := startFakeSMTPServer(t, smtpModeSuccess)
	require.NoError(t, testMailerFor(server).Send(testMessage()))

	from, to, messages := server.snapshot()
	assert.Equal(t, "<sender@example.test>", from)
	assert.Equal(t, "<owner@example.test>", to)
	require.Len(t, messages, 1)
}

func TestMailerClassifiesTemporaryReplyBeforeAcceptanceAsRetryable(t *testing.T) {
	server := startFakeSMTPServer(t, smtpModeTempRcpt)
	err := testMailerFor(server).Send(testMessage())
	require.Error(t, err)
	assert.True(t, IsRetryable(err))
	assert.False(t, IsUncertain(err))
	_, _, messages := server.snapshot()
	assert.Empty(t, messages, "a temporary pre-acceptance failure must not accept a message")
}

func TestMailerClassifiesTemporaryDataClosureReplyAsRetryable(t *testing.T) {
	server := startFakeSMTPServer(t, smtpModeTempDataDone)
	err := testMailerFor(server).Send(testMessage())
	require.Error(t, err)
	assert.True(t, IsRetryable(err))
	assert.False(t, IsUncertain(err))
}

func TestMailerClassifiesPermanentReplyAsNotRetryable(t *testing.T) {
	server := startFakeSMTPServer(t, smtpModePermMail)
	err := testMailerFor(server).Send(testMessage())
	require.Error(t, err)
	assert.False(t, IsRetryable(err))
	assert.False(t, IsUncertain(err))
}

func TestMailerClassifiesLostAcceptanceReplyAsUncertain(t *testing.T) {
	server := startFakeSMTPServer(t, smtpModeUncertain)
	err := testMailerFor(server).Send(testMessage())
	require.Error(t, err)
	assert.False(t, IsRetryable(err), "an unknown outcome must never be treated as safe to retry")
	assert.True(t, IsUncertain(err))
}

func TestMailerPreservesQuitErrorButMarksMessageAccepted(t *testing.T) {
	server := startFakeSMTPServer(t, smtpModeQuitClose)
	err := testMailerFor(server).Send(testMessage())
	require.Error(t, err)
	assert.True(t, IsAccepted(err), "final data acceptance happened before the failed QUIT")
	assert.False(t, IsRetryable(err))
	assert.False(t, IsUncertain(err))
	_, _, messages := server.snapshot()
	assert.Len(t, messages, 1)
}

func TestMailerSenderNameUsesConfiguredDisplayNameWithFallback(t *testing.T) {
	configured := &Mailer{From: "noreply@thingatlas.ru", FromName: "  Атлас Вещей  "}
	assert.Equal(t, "Атлас Вещей", configured.SenderName("ThingAtlas"))

	defaulted := &Mailer{From: "noreply@thingatlas.ru"}
	assert.Equal(t, "ThingAtlas", defaulted.SenderName("ThingAtlas"))
	assert.Equal(t, "Homebox", defaulted.SenderName("Homebox"))
}
