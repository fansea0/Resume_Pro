package mail

import "context"

type Message struct {
	From                  string
	ReplyTo               string
	To                    string
	Subject               string
	Text                  string
	HTML                  string
	AttachmentName        string
	AttachmentContentType string
	Attachment            []byte
}

type Mailer interface {
	Send(ctx context.Context, message Message) (string, error)
}
