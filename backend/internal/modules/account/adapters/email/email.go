package email

import (
	"crypto/tls"
	"errors"
	"fmt"
	"html"
	"net"
	"net/mail"
	"net/smtp"
	"strings"
	"time"
)

type EmailService struct {
	host     string
	port     int
	username string
	password string
	from     string
}

func NewEmailService(host string, port int, username, password, from string) *EmailService {
	return &EmailService{
		host:     host,
		port:     port,
		username: username,
		password: password,
		from:     from,
	}
}

// SendResetPasswordEmail 发送密码重置邮件
func (s *EmailService) SendResetPasswordEmail(to, resetLink string) error {
	subject := "CloudBox - 密码重置"
	body := fmt.Sprintf(`
<html>
<body style="font-family: Arial, sans-serif; padding: 20px;">
  <div style="max-width: 480px; margin: 0 auto; background: #fff; border-radius: 12px; border: 1px solid #e5e7eb; overflow: hidden;">
    <div style="background: #2F6BFF; padding: 24px; text-align: center;">
      <h1 style="color: #fff; margin: 0; font-size: 20px;">CloudBox</h1>
    </div>
    <div style="padding: 32px 24px;">
      <h2 style="margin: 0 0 12px; font-size: 18px; color: #1f2937;">重置你的密码</h2>
      <p style="margin: 0 0 24px; color: #6b7280; font-size: 14px; line-height: 1.6;">
        我们收到了你的密码重置请求。请点击下方按钮重置密码，此链接自申请起 30 分钟内有效。
      </p>
      <a href="%s" style="display: block; width: 100%%; background: #2F6BFF; color: #fff; text-align: center; padding: 12px 0; border-radius: 8px; text-decoration: none; font-weight: 600; font-size: 15px;">重置密码</a>
      <p style="margin: 24px 0 0; color: #9ca3af; font-size: 12px;">
        如果你没有请求重置密码，请忽略此邮件。<br>
        此链接将在申请后 30 分钟过期。
      </p>
    </div>
  </div>
</body>
</html>`, html.EscapeString(resetLink))

	return s.send(to, subject, body)
}

func (s *EmailService) send(to, subject, body string) error {
	for _, value := range []string{s.from, to} {
		parsed, err := mail.ParseAddress(value)
		if err != nil || parsed.Address != value || strings.ContainsAny(value, "\r\n") {
			return errors.New("invalid mail address")
		}
	}
	if strings.ContainsAny(subject, "\r\n") {
		return errors.New("invalid mail subject")
	}
	addr := net.JoinHostPort(s.host, fmt.Sprint(s.port))
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	if err = conn.SetDeadline(time.Now().Add(20 * time.Second)); err != nil {
		return err
	}
	tlsConfig := &tls.Config{ServerName: s.host, MinVersion: tls.VersionTLS12}
	if s.port == 465 {
		secure := tls.Client(conn, tlsConfig)
		if err = secure.Handshake(); err != nil {
			return err
		}
		conn = secure
	}
	client, err := smtp.NewClient(conn, s.host)
	if err != nil {
		return err
	}
	defer client.Close()
	if s.port != 465 {
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err = client.StartTLS(tlsConfig); err != nil {
				return err
			}
		} else if s.port == 587 {
			return errors.New("SMTP server does not support required STARTTLS")
		}
	}
	if s.username != "" {
		if err = client.Auth(smtp.PlainAuth("", s.username, s.password, s.host)); err != nil {
			return err
		}
	}
	if err = client.Mail(s.from); err != nil {
		return err
	}
	if err = client.Rcpt(to); err != nil {
		return err
	}
	writer, err := client.Data()
	if err != nil {
		return err
	}
	msg := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/html; charset=UTF-8\r\n\r\n%s", s.from, to, subject, body)
	if _, err = writer.Write([]byte(msg)); err != nil {
		return err
	}
	if err = writer.Close(); err != nil {
		return err
	}
	// DATA acceptance is the delivery boundary; a lost QUIT response must not retry.
	_ = client.Quit()
	return nil
}
