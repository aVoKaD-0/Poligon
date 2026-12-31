package platform

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/mail"
	"net/smtp"
	"os"
	"strings"
	"time"
)

type accountSMTP struct {
	addr, host, from, username, password, mode string
}

func loadAccountSMTP() (accountSMTP, error) {
	cfg := accountSMTP{
		addr: os.Getenv("SMTP_ADDR"), from: os.Getenv("SMTP_FROM"),
		username: os.Getenv("SMTP_USERNAME"), password: os.Getenv("SMTP_PASSWORD"),
		mode: os.Getenv("SMTP_MODE"),
	}
	if cfg == (accountSMTP{}) {
		return cfg, nil
	}
	host, port, err := net.SplitHostPort(cfg.addr)
	if err != nil || host == "" || port == "" || (cfg.username == "") != (cfg.password == "") {
		return cfg, errors.New("SMTP_ADDR must be host:port and SMTP credentials must be set as a pair")
	}
	from, err := accountEmail(cfg.from)
	if err != nil {
		return cfg, errors.New("SMTP_FROM must be a mailbox address")
	}
	if cfg.mode != "tls" && cfg.mode != "starttls" {
		return cfg, errors.New("SMTP_MODE must be tls or starttls")
	}
	cfg.host, cfg.from = host, from
	return cfg, nil
}

func accountEmail(value string) (string, error) {
	value = strings.ToLower(strings.TrimSpace(value))
	addr, err := mail.ParseAddress(value)
	local, domain, ok := strings.Cut(value, "@")
	if err != nil || addr.Address != value || !ok || len(local) > 64 || len(value) > 254 ||
		!strings.Contains(domain, ".") || strings.ContainsAny(value, " <>(),:;\\\"[]") ||
		strings.ContainsFunc(value, func(r rune) bool { return r < 33 || r > 126 }) {
		return "", invalid("Укажите корректный email")
	}
	return value, nil
}

func (cfg accountSMTP) send(ctx context.Context, to, subject, body string) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cfgTLS := &tls.Config{ServerName: cfg.host, MinVersion: tls.VersionTLS12}
	var dialer net.Dialer
	var conn net.Conn
	var err error
	if cfg.mode == "tls" {
		dialerTLS := tls.Dialer{NetDialer: &dialer, Config: cfgTLS}
		conn, err = dialerTLS.DialContext(ctx, "tcp", cfg.addr)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", cfg.addr)
	}
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	client, err := smtp.NewClient(conn, cfg.host)
	if err != nil {
		return err
	}
	if cfg.mode == "starttls" {
		if err = client.StartTLS(cfgTLS); err != nil {
			return err
		}
	}
	if cfg.username != "" {
		if err = client.Auth(smtp.PlainAuth("", cfg.username, cfg.password, cfg.host)); err != nil {
			return err
		}
	}
	if err = client.Mail(cfg.from); err != nil {
		return err
	}
	if err = client.Rcpt(to); err != nil {
		return err
	}
	data, err := client.Data()
	if err != nil {
		return err
	}
	headers := "From: " + cfg.from + "\r\nTo: " + to + "\r\nSubject: " + subject +
		"\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n"
	if _, err := io.WriteString(data, headers+body+"\r\n"); err != nil {
		return err
	}
	if err := data.Close(); err != nil {
		return err
	}
	_ = client.Quit()
	return nil
}
