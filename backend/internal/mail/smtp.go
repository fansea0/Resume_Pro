package mail

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	stdmail "net/mail"
	"net/smtp"
	"net/textproto"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type SMTPMailer struct{ config Config }

func NewSMTPMailer(config Config) *SMTPMailer { return &SMTPMailer{config: config} }

var _ Mailer = (*SMTPMailer)(nil)

func (m *SMTPMailer) Send(ctx context.Context, message Message) (id string, err error) {
	if !m.config.Enabled {
		return "", errors.New("mail: disabled")
	}
	if message.From == "" {
		message.From = m.config.FromAddress
	}
	if m.config.FromName != "" {
		if strings.ContainsAny(m.config.FromName, "\r\n\x00") || strings.ContainsAny(message.From, "\r\n\x00") {
			return "", errors.New("mail: invalid From header")
		}
		address, parseErr := stdmail.ParseAddress(message.From)
		if parseErr != nil {
			return "", parseErr
		}
		address.Name = m.config.FromName
		message.From = address.String()
	}
	raw, err := buildMIMEMessage(message)
	if err != nil {
		return "", err
	}
	from, err := stdmail.ParseAddress(message.From)
	if err != nil {
		return "", err
	}
	to, err := stdmail.ParseAddress(message.To)
	if err != nil {
		return "", err
	}
	timeout := m.config.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(m.config.Host, strconv.Itoa(m.config.Port)))
	if err != nil {
		return "", err
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		return "", err
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	client, err := smtp.NewClient(conn, m.config.Host)
	if err != nil {
		return "", err
	}
	// Extension 会吞掉 EHLO/HELO 错误，先显式握手以保留原始错误。
	if err := client.Hello("localhost"); err != nil {
		return "", err
	}
	if m.config.StartTLS {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return "", errors.New("mail: SMTP server does not support STARTTLS")
		}
		if err := client.StartTLS(&tls.Config{ServerName: m.config.Host, MinVersion: tls.VersionTLS12}); err != nil {
			return "", err
		}
	}
	if m.config.Username != "" {
		if err := client.Auth(smtp.PlainAuth("", m.config.Username, m.config.Password, m.config.Host)); err != nil {
			return "", err
		}
	}
	if err := client.Mail(from.Address); err != nil {
		return "", err
	}
	if err := client.Rcpt(to.Address); err != nil {
		return "", err
	}
	if err := beginSMTPData(client.Text); err != nil {
		return "", err
	}
	writer := client.Text.DotWriter()
	if _, err := writer.Write(raw); err != nil {
		return "", err
	}
	if err := writer.Close(); err != nil {
		return "", &UnknownDeliveryError{Err: err}
	}
	if err := readSMTPDataReply(client.Text.R); err != nil {
		var reply *textproto.Error
		if errors.As(err, &reply) && reply.Code >= 400 && reply.Code < 600 {
			return "", err
		}
		// DATA 终止符可能已到达服务端；丢失或异常的回执不能证明拒收。
		return "", &UnknownDeliveryError{Err: err}
	}
	// 只使用 DATA 状态码，不解析服务商私有的消息 ID。
	if err := client.Quit(); err != nil {
		return "", &AcceptedError{Err: err}
	}
	return "", nil
}

func beginSMTPData(conn *textproto.Conn) error {
	id, err := conn.Cmd("DATA")
	if err != nil {
		return err
	}
	conn.StartResponse(id)
	defer conn.EndResponse(id)
	_, _, err = conn.ReadResponse(354)
	return err
}

// net/textproto 的 ReadResponse 会丢失行结束信息，并拒绝无文本回执。
func readSMTPDataReply(reader *bufio.Reader) error {
	const invalidReply = textproto.ProtocolError("invalid SMTP DATA reply line")
	var previousCode int
	for {
		line, err := reader.ReadSlice('\n')
		if err != nil {
			return err
		}
		line, complete := bytes.CutSuffix(line, []byte("\r\n"))
		if !complete || len(line) < 3 || bytes.IndexByte(line, '\r') >= 0 {
			return invalidReply
		}
		var code int
		for _, digit := range line[:3] {
			if digit < '0' || digit > '9' {
				return invalidReply
			}
			code = code*10 + int(digit-'0')
		}
		if code < 200 || code >= 600 || (previousCode != 0 && previousCode != code) {
			return invalidReply
		}
		if len(line) > 3 {
			switch line[3] {
			case '-':
				previousCode = code
				continue
			case ' ':
			default:
				return invalidReply
			}
		}
		if code == 250 {
			return nil
		}
		return &textproto.Error{Code: code, Msg: "unexpected SMTP DATA reply"}
	}
}

func buildMIMEMessage(message Message) ([]byte, error) {
	for _, value := range []string{message.From, message.ReplyTo, message.To, message.Subject, message.AttachmentName, message.AttachmentContentType} {
		if strings.ContainsAny(value, "\r\n\x00") {
			return nil, errors.New("mail: invalid header value")
		}
	}
	var buf bytes.Buffer
	mixed := multipart.NewWriter(&buf)
	for _, header := range [][2]string{{"From", message.From}, {"To", message.To}, {"Reply-To", message.ReplyTo}} {
		if header[0] == "Reply-To" && header[1] == "" {
			continue
		}
		address, err := stdmail.ParseAddress(header[1])
		if err != nil {
			return nil, err
		}
		// 地址不带名称时使用普通邮箱格式。
		value := address.Address
		if address.Name != "" {
			value = address.String()
		}
		buf.WriteString(header[0] + ": " + value + "\r\n")
	}
	buf.WriteString("Subject: " + foldSubject(message.Subject) + "\r\n")
	buf.WriteString("Date: " + time.Now().Format(time.RFC1123Z) + "\r\n")
	buf.WriteString("MIME-Version: 1.0\r\nContent-Type: " + mime.FormatMediaType("multipart/mixed", map[string]string{"boundary": mixed.Boundary()}) + "\r\n\r\n")
	if message.Text != "" && message.HTML != "" {
		var alternativeBody bytes.Buffer
		alternative := multipart.NewWriter(&alternativeBody)
		if err := writeTextPart(alternative, "text/plain", message.Text); err != nil {
			return nil, err
		}
		if err := writeTextPart(alternative, "text/html", message.HTML); err != nil {
			return nil, err
		}
		if err := alternative.Close(); err != nil {
			return nil, err
		}
		header := textproto.MIMEHeader{"Content-Type": {mime.FormatMediaType("multipart/alternative", map[string]string{"boundary": alternative.Boundary()})}}
		part, err := mixed.CreatePart(header)
		if err != nil {
			return nil, err
		}
		if _, err := part.Write(alternativeBody.Bytes()); err != nil {
			return nil, err
		}
	} else {
		kind, body := "text/plain", message.Text
		if message.HTML != "" {
			kind, body = "text/html", message.HTML
		}
		if err := writeTextPart(mixed, kind, body); err != nil {
			return nil, err
		}
	}
	if len(message.Attachment) > 0 {
		if message.AttachmentName == "" {
			return nil, errors.New("mail: attachment name is required")
		}
		contentType := message.AttachmentContentType
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		mediaType, params, err := mime.ParseMediaType(contentType)
		if err != nil {
			return nil, err
		}
		header := textproto.MIMEHeader{
			"Content-Type":              {mime.FormatMediaType(mediaType, params)},
			"Content-Disposition":       {mime.FormatMediaType("attachment", map[string]string{"filename": message.AttachmentName})},
			"Content-Transfer-Encoding": {"base64"},
		}
		part, err := mixed.CreatePart(header)
		if err != nil {
			return nil, err
		}
		// 57 字节编码后为 76 字符，符合 MIME base64 行长限制。
		for offset := 0; offset < len(message.Attachment); offset += 57 {
			end := min(offset+57, len(message.Attachment))
			if _, err := io.WriteString(part, base64.StdEncoding.EncodeToString(message.Attachment[offset:end])+"\r\n"); err != nil {
				return nil, err
			}
		}
	}
	if err := mixed.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeTextPart(writer *multipart.Writer, mediaType, body string) error {
	part, err := writer.CreatePart(textproto.MIMEHeader{"Content-Type": {mediaType + "; charset=UTF-8"}, "Content-Transfer-Encoding": {"quoted-printable"}})
	if err != nil {
		return err
	}
	encoder := quotedprintable.NewWriter(part)
	if _, err := io.WriteString(encoder, body); err != nil {
		return err
	}
	return encoder.Close()
}

// AcceptedError 表示服务器已确认 DATA，但关闭连接失败。调用方应记为已投递，不得重发。
type AcceptedError struct{ Err error }

func (e *AcceptedError) Error() string {
	return "mail: message accepted, SMTP close failed: " + e.Err.Error()
}
func (e *AcceptedError) Unwrap() error { return e.Err }

// IsAccepted 判断发信错误是否发生在服务端确认接收之后。
func IsAccepted(err error) bool { var accepted *AcceptedError; return errors.As(err, &accepted) }

// UnknownDeliveryError 表示 DATA 结束时无法确认服务端是否接收，不能据此重发。
type UnknownDeliveryError struct{ Err error }

func (e *UnknownDeliveryError) Error() string { return "mail: SMTP DATA outcome is unknown" }
func (e *UnknownDeliveryError) Unwrap() error { return e.Err }

// IsUnknown 判断 DATA 回执是否无法确认。
func IsUnknown(err error) bool { var unknown *UnknownDeliveryError; return errors.As(err, &unknown) }

func foldSubject(subject string) string {
	encoded := mime.BEncoding.Encode("UTF-8", subject)
	if encoded != subject {
		return strings.ReplaceAll(encoded, " ", "\r\n ")
	}
	if len(subject) <= 69 {
		return subject
	}
	// ASCII 超长主题也转为 encoded-word，避免折行改变原始空格。
	var words []string
	for len(subject) > 0 {
		end := min(45, len(subject))
		for end < len(subject) && !utf8.RuneStart(subject[end]) {
			end--
		}
		words = append(words, "=?UTF-8?b?"+base64.StdEncoding.EncodeToString([]byte(subject[:end]))+"?=")
		subject = subject[end:]
	}
	return strings.Join(words, "\r\n ")
}
