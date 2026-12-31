package clients

import (
	"context"
	"time"
)

// Address identifies a sender or recipient for a provider-neutral email.
// Email is the routing address; Name is an optional display name.
type Address struct {
	Email string
	Name  string
}

// Recipient is one email recipient and its optional template variables.
// Variables override operation-wide Email.Variables for this recipient.
type Recipient struct {
	Address
	Variables map[string]any
}

// Email is a provider-neutral message submission.
// Headers and template variables are supplied by the application; implementations
// may add their own provider request metadata.
type Email struct {
	From       Address
	To         []Recipient
	Subject    string
	TemplateID string
	Text       string
	Variables  map[string]any
	Headers    map[string]string
}

// SendResult reports provider identifiers for recipients accepted by Send.
// Recipients follows the input Email.To order when a complete result is returned.
type SendResult struct {
	Recipients []RecipientResult
}

// RecipientResult identifies one recipient's provider-side message.
// PMUID is provider-specific and may be empty only in an invalid partial result.
type RecipientResult struct {
	PMUID string
}

// EmailClient submits a provider-neutral email without durable retry state.
// Send performs at most one provider request and returns one result per input
// recipient in input order, or an error describing rejection or transport failure.
type EmailClient interface {
	Send(context.Context, Email) (SendResult, error)
}

// VerifyRequest identifies a provider-side message for recovery verification.
// CorrelationID identifies the logical send; Recipient identifies its recipient;
// SentAt and provider-specific implementations determine the lookup window.
type VerifyRequest struct {
	CorrelationID string
	Recipient     string
	SentAt        time.Time
}

// VerifyResult reports whether provider records identify a message.
// Found and PMUID are false and empty, respectively, when no unique match exists.
type VerifyResult struct {
	Found bool
	PMUID string
}

// EmailVerifier resolves ambiguous email submissions through provider records.
// A verifier must report Found only for a unique provider match; ErrAmbiguous
// or provider-specific errors are returned when recovery cannot proceed safely.
type EmailVerifier interface {
	Verify(context.Context, VerifyRequest) (VerifyResult, error)
}

// CorrelationHeader carries the application-owned correlation ID in Email.Headers.
const CorrelationHeader = "X-Pubnight-Message-ID"
