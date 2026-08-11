// Package mailer sends templated emails behind a Mailer interface. One
// implementation (Mailtrap) exists today; adding another means writing a
// new type that satisfies Mailer, not touching anything that calls Send.
package mailer

import "embed"

const (
	FromName               = "GopherSocial"
	UserInvitationTemplate = "user_invitation.tmpl"
)

//go:embed templates
var templatesFS embed.FS

type Mailer interface {
	// Send renders templateName with data and delivers it to
	// recipientEmail. When sandbox is true, no real email reaches the
	// recipient — see MailtrapMailer for what that means concretely.
	Send(templateName, recipientName, recipientEmail string, data any, sandbox bool) error
}
