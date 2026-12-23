package email

import (
	"bufio"
	"fmt"
	"net"
	"strings"
	"testing"
)

func TestSMTPTemporaryFailureAndSubsequentDelivery(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	done := make(chan struct{})
	defer func() { listener.Close(); <-done }()
	go func() {
		defer close(done)
		for i := 0; i < 2; i++ {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			r := bufio.NewReader(conn)
			fmt.Fprint(conn, "220 test SMTP\r\n")
			for {
				line, err := r.ReadString('\n')
				if err != nil {
					break
				}
				switch {
				case strings.HasPrefix(line, "EHLO"), strings.HasPrefix(line, "HELO"):
					fmt.Fprint(conn, "250 test\r\n")
				case strings.HasPrefix(line, "MAIL"):
					fmt.Fprint(conn, "250 ok\r\n")
				case strings.HasPrefix(line, "RCPT"):
					if i == 0 {
						fmt.Fprint(conn, "451 temporarily unavailable\r\n")
					} else {
						fmt.Fprint(conn, "250 ok\r\n")
					}
				case strings.HasPrefix(line, "DATA"):
					fmt.Fprint(conn, "354 data\r\n")
					for {
						l, e := r.ReadString('\n')
						if e != nil || l == ".\r\n" {
							break
						}
					}
					fmt.Fprint(conn, "250 accepted\r\n")
				case strings.HasPrefix(line, "QUIT"):
					conn.Close()
				}
			}
			conn.Close()
		}
	}()
	sender := NewEmailService("127.0.0.1", listener.Addr().(*net.TCPAddr).Port, "", "", "sender@example.test")
	if err = sender.SendResetPasswordEmail("user@example.test", "https://example.test/reset?token=test"); err == nil {
		t.Fatal("temporary failure hidden")
	}
	if err = sender.SendResetPasswordEmail("user@example.test", "https://example.test/reset?token=test"); err != nil {
		t.Fatal(err)
	}
}
func TestRejectsMailHeaderInjection(t *testing.T) {
	sender := NewEmailService("", 1, "", "", "sender@example.test")
	if err := sender.SendResetPasswordEmail("user@example.test\r\nBcc: other@example.test", "test"); err == nil {
		t.Fatal("header injection accepted")
	}
}
