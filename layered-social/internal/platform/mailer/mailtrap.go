package mailer

import (
	"bytes"
	"fmt"
	"text/template"

	gomail "gopkg.in/mail.v2"
)

type MailtrapMailer struct {
	fromEmail string
	apiKey    string
}

func NewMailtrapMailer(apiKey, fromEmail string) (*MailtrapMailer, error) {
	if apiKey == "" {
		return nil, fmt.Errorf("mailtrap api key is required")
	}
	return &MailtrapMailer{apiKey: apiKey, fromEmail: fromEmail}, nil
}

func (m *MailtrapMailer) Send(templateName, recipientName, recipientEmail string, data any, sandbox bool) error {
	tmpl, err := template.ParseFS(templatesFS, "templates/"+templateName)
	if err != nil {
		return fmt.Errorf("parse template: %w", err)
	}

	subject := new(bytes.Buffer)
	if err := tmpl.ExecuteTemplate(subject, "subject", data); err != nil {
		return fmt.Errorf("render subject: %w", err)
	}

	body := new(bytes.Buffer)
	if err := tmpl.ExecuteTemplate(body, "body", data); err != nil {
		return fmt.Errorf("render body: %w", err)
	}

	message := gomail.NewMessage()
	message.SetHeader("From", m.fromEmail)
	message.SetHeader("To", recipientEmail)
	message.SetHeader("Subject", subject.String())
	message.AddAlternative("text/html", body.String())

	// Mailtrap Testing (sandbox) and Mailtrap Sending (live) are two
	// distinct SMTP endpoints. Routing through the right one is what
	// makes the sandbox flag actually mean something, instead of every
	// environment silently sending real mail through the live relay.
	host := "live.smtp.mailtrap.io"
	if sandbox {
		host = "sandbox.smtp.mailtrap.io"
	}

	dialer := gomail.NewDialer(host, 587, "api", m.apiKey)
	return dialer.DialAndSend(message)
}
