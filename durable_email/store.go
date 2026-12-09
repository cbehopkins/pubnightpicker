package durableemail

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"time"

	"cellar/pkg/cellar"
)

// Progress states of a recipient row.
const (
	StatePending         = "Pending"
	StateAccepted        = "Accepted"
	StateRecovery        = "Recovery"
	StateRecoveryWaiting = "RecoveryWaiting"
	StateUnknown         = "Unknown"
	StateMissingAddress  = "MissingAddress"
	StateRateLimited     = "RateLimited"
	StateRefused         = "Refused"
	StateSent            = "Sent"
	StateDelivered       = "Delivered"
	StateOpened          = "Opened"
	StateClicked         = "Clicked"
	StateSpamComplaint   = "SpamComplaint"
	StateHardBounced     = "HardBounced"
)

// DeliveryEvent is a provider-neutral event reported by a delivery webhook.
type DeliveryEvent string

const (
	EventSent          DeliveryEvent = "Sent"
	EventDelivered     DeliveryEvent = "Delivered"
	EventSoftBounce    DeliveryEvent = "SoftBounce"
	EventHardBounce    DeliveryEvent = "HardBounce"
	EventProxyOpen     DeliveryEvent = "ProxyOpen"
	EventHumanOpen     DeliveryEvent = "HumanOpen"
	EventClick         DeliveryEvent = "Click"
	EventSpamComplaint DeliveryEvent = "SpamComplaint"
)

// Store owns durable email data stored in a caller-owned database.
type Store struct {
	db *sql.DB
}

// NewStore creates the durable email tables if they do not already exist.
func NewStore(db *sql.DB) (*Store, error) {
	if db == nil {
		return nil, errors.New("db is required")
	}

	tx, err := db.Begin()
	if err != nil {
		return nil, fmt.Errorf("begin durable email schema transaction: %w", err)
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`
		CREATE TABLE IF NOT EXISTS email_requests (
			idempotency_token TEXT NOT NULL PRIMARY KEY,
			message_id TEXT NOT NULL UNIQUE,
			sender_email TEXT NOT NULL,
			sender_name TEXT NOT NULL,
			subject TEXT NOT NULL,
			template_id TEXT NOT NULL,
			text TEXT NOT NULL,
			variables TEXT NOT NULL,
			headers TEXT NOT NULL,
			metadata TEXT NOT NULL DEFAULT '{}'
		);
	`); err != nil {
		return nil, fmt.Errorf("create email_requests schema: %w", err)
	}
	var hasMetadata int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('email_requests') WHERE name = 'metadata'`).Scan(&hasMetadata); err != nil {
		return nil, fmt.Errorf("inspect email request metadata schema: %w", err)
	}
	if hasMetadata == 0 {
		if _, err := tx.Exec(`ALTER TABLE email_requests ADD COLUMN metadata TEXT NOT NULL DEFAULT '{}'`); err != nil {
			return nil, fmt.Errorf("add email request metadata: %w", err)
		}
	}

	if _, err := tx.Exec(`
		CREATE TABLE IF NOT EXISTS email_progress (
			idempotency_token TEXT NOT NULL,
			recipient TEXT NOT NULL,
			recipient_name TEXT NOT NULL,
			state TEXT NOT NULL,
			pmuid TEXT,
			variables TEXT NOT NULL,
			submitted_at DATETIME,
			PRIMARY KEY (idempotency_token, recipient)
		);
	`); err != nil {
		return nil, fmt.Errorf("create email_progress schema: %w", err)
	}

	if _, err := tx.Exec(`
		CREATE TABLE IF NOT EXISTS email_events (
			id INTEGER PRIMARY KEY,
			idempotency_token TEXT NOT NULL,
			recipient TEXT NOT NULL,
			event TEXT NOT NULL,
			recorded_at DATETIME NOT NULL
		);
	`); err != nil {
		return nil, fmt.Errorf("create email_events schema: %w", err)
	}

	// The progress primary key cannot serve queries that do not lead with the token.
	if _, err := tx.Exec(`
		CREATE INDEX IF NOT EXISTS email_progress_recipient
			ON email_progress (recipient);
	`); err != nil {
		return nil, fmt.Errorf("create email_progress recipient index: %w", err)
	}

	if _, err := tx.Exec(`
		CREATE INDEX IF NOT EXISTS email_progress_state
			ON email_progress (state);
	`); err != nil {
		return nil, fmt.Errorf("create email_progress state index: %w", err)
	}
	if _, err := tx.Exec(`
		CREATE INDEX IF NOT EXISTS email_events_recipient
			ON email_events (idempotency_token, recipient, id);
	`); err != nil {
		return nil, fmt.Errorf("create email_events recipient index: %w", err)
	}

	if _, err := tx.Exec(`
		CREATE TABLE IF NOT EXISTS email_ownership (
			user_id TEXT NOT NULL,
			idempotency_token TEXT NOT NULL,
			recipient TEXT NOT NULL,
			created_at DATETIME NOT NULL,
			PRIMARY KEY (user_id, idempotency_token, recipient),
			UNIQUE (idempotency_token, recipient)
		);
		CREATE INDEX IF NOT EXISTS email_ownership_recent
			ON email_ownership (user_id, created_at DESC);
	`); err != nil {
		return nil, fmt.Errorf("create email ownership schema: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit durable email schema: %w", err)
	}

	return &Store{db: db}, nil
}

// RecoverSubmissions marks interrupted submissions before Cellar starts.
func (s *Store) RecoverSubmissions(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE email_progress SET state = ?
		WHERE state = ? AND submitted_at IS NOT NULL
	`, StateRecovery, StatePending)
	return err
}

// RecordEvent stores a correlated webhook event and advances recipient progress.
func (s *Store) RecordEvent(ctx context.Context, messageID, recipient string, event DeliveryEvent) error {
	if !validDeliveryEvent(event) {
		return fmt.Errorf("unknown delivery event %q", event)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin delivery event: %w", err)
	}
	defer tx.Rollback()

	var token, state string
	if err := tx.QueryRowContext(ctx, `
		SELECT p.idempotency_token, p.state FROM email_progress p
		JOIN email_requests r ON r.idempotency_token = p.idempotency_token
		WHERE r.message_id = ? AND p.recipient = ?
	`, messageID, recipient).Scan(&token, &state); err != nil {
		return fmt.Errorf("find delivery recipient: %w", err)
	}

	next := eventState(state, event)
	if next != state {
		if _, err := tx.ExecContext(ctx, `
			UPDATE email_progress SET state = ?
			WHERE idempotency_token = ? AND recipient = ?
		`, next, token, recipient); err != nil {
			return fmt.Errorf("update delivery progress: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO email_events (idempotency_token, recipient, event, recorded_at)
		VALUES (?, ?, ?, ?)
	`, token, recipient, event, time.Now().UTC()); err != nil {
		return fmt.Errorf("record delivery event: %w", err)
	}
	return tx.Commit()
}

func validDeliveryEvent(event DeliveryEvent) bool {
	switch event {
	case EventSent, EventDelivered, EventSoftBounce, EventHardBounce,
		EventProxyOpen, EventHumanOpen, EventClick, EventSpamComplaint:
		return true
	}
	return false
}

func eventState(state string, event DeliveryEvent) string {
	if state == StateRefused || state == StateHardBounced || state == StateSpamComplaint {
		return state
	}
	advance := func(target string) string {
		if state == StatePending || state == StateRecovery || state == StateRecoveryWaiting || state == StateAccepted {
			return target
		}
		return state
	}
	switch event {
	case EventSent, EventSoftBounce, EventProxyOpen:
		return advance(StateSent)
	case EventDelivered:
		if state == StateSent {
			return StateDelivered
		}
		return advance(StateDelivered)
	case EventHumanOpen:
		if state == StateSent || state == StateDelivered {
			return StateOpened
		}
		return advance(StateOpened)
	case EventClick:
		if state == StateSent || state == StateDelivered || state == StateOpened {
			return StateClicked
		}
		return advance(StateClicked)
	case EventSpamComplaint:
		return StateSpamComplaint
	case EventHardBounce:
		if state == StateClicked || state == StateOpened || state == StateDelivered {
			return state
		}
		return StateHardBounced
	}
	return state
}

// durableRequest is the operation-wide data needed to rebuild a provider request.
type durableRequest struct {
	messageID   string
	senderEmail string
	senderName  string
	subject     string
	templateID  string
	text        string
	variables   map[string]any
	headers     map[string]string
	metadata    map[string]string
}

// durableRecipient is the recipient-specific data needed to rebuild a provider request.
type durableRecipient struct {
	email     string
	name      string
	variables map[string]any
}

// insertRequestWork stores the request and its recipient rows in one transaction.
func (s *Store) insertRequestWork(request SendRequest) (cellar.ApplicationWork, error) {
	messageID, err := newMessageID()
	if err != nil {
		return nil, err
	}
	commonVariables, err := marshalObject(request.Variables)
	if err != nil {
		return nil, fmt.Errorf("encode request variables: %w", err)
	}
	headers, err := marshalObject(request.Headers)
	if err != nil {
		return nil, fmt.Errorf("encode request headers: %w", err)
	}
	metadata, err := marshalObject(request.Metadata)
	if err != nil {
		return nil, fmt.Errorf("encode request metadata: %w", err)
	}

	type recipientRow struct {
		userID    string
		email     string
		name      string
		variables string
	}
	rows := make([]recipientRow, 0, len(request.Recipients))
	wanted := make(map[string]recipientRow, len(request.Recipients))
	for _, recipient := range request.Recipients {
		variables, err := marshalObject(recipient.Variables)
		if err != nil {
			return nil, fmt.Errorf("encode variables for %q: %w", recipient.Email, err)
		}
		if _, exists := wanted[recipient.Email]; exists {
			return nil, fmt.Errorf("duplicate recipient %q", recipient.Email)
		}
		row := recipientRow{userID: recipient.UserID, email: recipient.Email, name: recipient.Name, variables: variables}
		rows = append(rows, row)
		wanted[recipient.Email] = row
	}

	return func(tx cellar.ApplicationTx) error {
		var senderEmail, senderName, subject, templateID, text, storedVariables, storedHeaders, storedMetadata string
		err := tx.QueryRow(`
			SELECT sender_email, sender_name, subject, template_id, text, variables, headers, metadata
			FROM email_requests WHERE idempotency_token = ?
		`, request.IdempotencyToken).Scan(&senderEmail, &senderName, &subject, &templateID, &text, &storedVariables, &storedHeaders, &storedMetadata)
		if err == nil {
			if senderEmail != request.SenderEmail || senderName != request.SenderName || subject != request.Subject ||
				templateID != request.TemplateID || text != request.Text ||
				!sameJSON(storedVariables, commonVariables) || !sameJSON(storedHeaders, headers) || !sameJSON(storedMetadata, metadata) {
				return fmt.Errorf("conflicting request for idempotency token %q", request.IdempotencyToken)
			}
			storedRows, err := tx.Query(`
				SELECT p.recipient, p.recipient_name, p.variables,
					COALESCE((SELECT o.user_id FROM email_ownership o
						WHERE o.idempotency_token = p.idempotency_token AND o.recipient = p.recipient), '')
				FROM email_progress p WHERE p.idempotency_token = ?
			`, request.IdempotencyToken)
			if err != nil {
				return err
			}
			seen := 0
			for storedRows.Next() {
				var email, name, variables, userID string
				if err := storedRows.Scan(&email, &name, &variables, &userID); err != nil {
					storedRows.Close()
					return err
				}
				row, exists := wanted[email]
				if !exists || row.userID != userID || row.name != name || !sameJSON(row.variables, variables) {
					storedRows.Close()
					return fmt.Errorf("conflicting recipients for idempotency token %q", request.IdempotencyToken)
				}
				seen++
			}
			err = storedRows.Err()
			storedRows.Close()
			if err != nil {
				return err
			}
			if seen != len(wanted) {
				return fmt.Errorf("conflicting recipients for idempotency token %q", request.IdempotencyToken)
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err := tx.Exec(`
			INSERT INTO email_requests (
				idempotency_token, message_id, sender_email, sender_name, subject,
				template_id, text, variables, headers, metadata
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, request.IdempotencyToken, messageID, request.SenderEmail, request.SenderName, request.Subject,
			request.TemplateID, request.Text, commonVariables, headers, metadata); err != nil {
			return fmt.Errorf("insert email request: %w", err)
		}

		for _, row := range rows {
			if err := tx.Exec(`
				INSERT INTO email_progress (
					idempotency_token, recipient, recipient_name, state, variables
				) VALUES (?, ?, ?, ?, ?)
			`, request.IdempotencyToken, row.email, row.name, StatePending, row.variables); err != nil {
				return fmt.Errorf("insert progress for %q: %w", row.email, err)
			}
			if row.userID != "" {
				if err := tx.Exec(`
					INSERT INTO email_ownership (user_id, idempotency_token, recipient, created_at)
					VALUES (?, ?, ?, ?)
				`, row.userID, request.IdempotencyToken, row.email, time.Now().UTC()); err != nil {
					return fmt.Errorf("insert email ownership: %w", err)
				}
			}
		}
		return nil
	}, nil
}

func sameJSON(first, second string) bool {
	var firstValue, secondValue any
	// FIXME: Can we remove this use of reflect?
	return json.Unmarshal([]byte(first), &firstValue) == nil &&
		json.Unmarshal([]byte(second), &secondValue) == nil &&
		reflect.DeepEqual(firstValue, secondValue)
}

// request reads the operation-wide data for a Send operation.
func (s *Store) request(ctx context.Context, token string) (durableRequest, error) {
	var found durableRequest
	var variables, headers, metadata string
	if err := s.db.QueryRowContext(ctx, `
		SELECT message_id, sender_email, sender_name, subject, template_id, text, variables, headers, metadata
		FROM email_requests
		WHERE idempotency_token = ?
	`, token).Scan(&found.messageID, &found.senderEmail, &found.senderName, &found.subject, &found.templateID, &found.text, &variables, &headers, &metadata); err != nil {
		return durableRequest{}, err
	}

	if err := json.Unmarshal([]byte(variables), &found.variables); err != nil {
		return durableRequest{}, fmt.Errorf("decode request variables: %w", err)
	}
	if err := json.Unmarshal([]byte(headers), &found.headers); err != nil {
		return durableRequest{}, fmt.Errorf("decode request headers: %w", err)
	}
	if err := json.Unmarshal([]byte(metadata), &found.metadata); err != nil {
		return durableRequest{}, fmt.Errorf("decode request metadata: %w", err)
	}
	return found, nil
}

// pendingRecipients lists the recipients still eligible for submission.
// AdmitTestOutcome records a test-email outcome that occurs before provider submission.
func (s *Store) AdmitTestOutcome(ctx context.Context, request SendRequest, state string) error {
	if request.IdempotencyToken == "" || (state != StateMissingAddress && state != StateRateLimited) {
		return fmt.Errorf("invalid test email outcome admission")
	}
	recipient := ""
	if len(request.Recipients) > 0 {
		recipient = request.Recipients[0].Email
	}
	userID := ""
	if len(request.Recipients) > 0 {
		userID = request.Recipients[0].UserID
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var existing string
	err = tx.QueryRowContext(ctx, `SELECT subject FROM email_requests WHERE idempotency_token = ?`, request.IdempotencyToken).Scan(&existing)
	if err == nil {
		if existing != request.Subject {
			return fmt.Errorf("conflicting test email request for idempotency token %q", request.IdempotencyToken)
		}
		return tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	messageID := request.IdempotencyToken
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO email_requests (
			idempotency_token, message_id, sender_email, sender_name, subject,
			template_id, text, variables, headers, metadata
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, request.IdempotencyToken, messageID, request.SenderEmail, request.SenderName, request.Subject,
		request.TemplateID, request.Text, `{}`, `{}`, `{}`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO email_progress (
			idempotency_token, recipient, recipient_name, state, variables
		) VALUES (?, ?, ?, ?, ?)
	`, request.IdempotencyToken, recipient, "", state, `{}`); err != nil {
		return err
	}
	if userID != "" {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO email_ownership (user_id, idempotency_token, recipient, created_at)
			VALUES (?, ?, ?, ?)
		`, userID, request.IdempotencyToken, recipient, time.Now().UTC()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) pendingRecipients(ctx context.Context, token string) ([]durableRecipient, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT recipient, recipient_name, variables
		FROM email_progress
		WHERE idempotency_token = ? AND state = ?
		ORDER BY recipient
	`, token, StatePending)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var pending []durableRecipient
	for rows.Next() {
		var recipient durableRecipient
		var variables string
		if err := rows.Scan(&recipient.email, &recipient.name, &variables); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(variables), &recipient.variables); err != nil {
			return nil, fmt.Errorf("decode variables for %q: %w", recipient.email, err)
		}
		pending = append(pending, recipient)
	}
	return pending, rows.Err()
}

// acceptBestEffort records the acceptance of all pending recipients without retrying on failure.
// Useful for when we have notifications disabled.
func (s *Store) acceptBestEffort(ctx context.Context, token, messageID string, pending []durableRecipient) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for index, recipient := range pending {
		result, err := tx.ExecContext(ctx, `
			UPDATE email_progress SET state = ?, pmuid = ?, submitted_at = NULL
			WHERE idempotency_token = ? AND recipient = ? AND state = ? AND submitted_at IS NULL
		`, StateAccepted, fmt.Sprintf("suppressed:%s:%d", messageID, index), token, recipient.email, StatePending)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count != 1 {
			return fmt.Errorf("best-effort recipient is no longer pending")
		}
	}
	return tx.Commit()
}

// markSubmitted records the submission time of every pending recipient.
func (s *Store) markSubmitted(ctx context.Context, token string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE email_progress
		SET submitted_at = ?
		WHERE idempotency_token = ? AND state = ?
	`, at, token, StatePending)
	return err
}

// verifyCandidate is a submitted recipient whose acceptance is still unknown.
type verifyCandidate struct {
	recipient   string
	submittedAt time.Time
}

func (s *Store) recoveryCandidates(ctx context.Context, token string) ([]verifyCandidate, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT recipient, submitted_at
		FROM email_progress
		WHERE idempotency_token = ? AND state = ?
		ORDER BY recipient
	`, token, StateRecovery)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var candidates []verifyCandidate
	for rows.Next() {
		var candidate verifyCandidate
		if err := rows.Scan(&candidate.recipient, &candidate.submittedAt); err != nil {
			return nil, err
		}
		candidates = append(candidates, candidate)
	}
	return candidates, rows.Err()
}

func (s *Store) waitingRecipients(ctx context.Context, token string) ([]verifyCandidate, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT recipient, submitted_at FROM email_progress
		WHERE idempotency_token = ? AND state = ? ORDER BY recipient
	`, token, StateRecoveryWaiting)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var candidates []verifyCandidate
	for rows.Next() {
		var candidate verifyCandidate
		if err := rows.Scan(&candidate.recipient, &candidate.submittedAt); err != nil {
			return nil, err
		}
		candidates = append(candidates, candidate)
	}
	return candidates, rows.Err()
}

func (s *Store) waitingRecipient(ctx context.Context, token, recipient string) (time.Time, bool, error) {
	var submittedAt time.Time
	err := s.db.QueryRowContext(ctx, `
		SELECT submitted_at FROM email_progress
		WHERE idempotency_token = ? AND recipient = ? AND state = ?
	`, token, recipient, StateRecoveryWaiting).Scan(&submittedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, nil
	}
	return submittedAt, err == nil, err
}

func (s *Store) hasUnresolved(ctx context.Context, token string) (bool, error) {
	var count int
	err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM email_progress
		WHERE idempotency_token = ? AND state IN (?, ?)
	`, token, StateRecovery, StateRecoveryWaiting).Scan(&count)
	return count > 0, err
}

func (s *Store) recoverWork(token string) cellar.ApplicationWork {
	return func(tx cellar.ApplicationTx) error {
		return tx.Exec(`
			UPDATE email_progress SET state = ?
			WHERE idempotency_token = ? AND state = ? AND submitted_at IS NOT NULL
		`, StateRecovery, token, StatePending)
	}
}

func (s *Store) waitWork(token string) cellar.ApplicationWork {
	return func(tx cellar.ApplicationTx) error {
		return tx.Exec(`
			UPDATE email_progress SET state = ?
			WHERE idempotency_token = ? AND state = ?
		`, StateRecoveryWaiting, token, StateRecovery)
	}
}

func (s *Store) absentWork(token, recipient string) cellar.ApplicationWork {
	return func(tx cellar.ApplicationTx) error {
		return tx.Exec(`
			UPDATE email_progress SET state = ?, submitted_at = NULL
			WHERE idempotency_token = ? AND recipient = ? AND state = ?
		`, StatePending, token, recipient, StateRecoveryWaiting)
	}
}

// acceptWork records provider acceptance atomically with cell completion.
func (s *Store) acceptWork(token, recipient, pmuid string) cellar.ApplicationWork {
	return func(tx cellar.ApplicationTx) error {
		return tx.Exec(`
			UPDATE email_progress
			SET state = CASE WHEN state = ? THEN ? ELSE state END,
			    pmuid = COALESCE(pmuid, ?)
			WHERE idempotency_token = ? AND recipient = ? AND state IN (?, ?, ?, ?, ?, ?, ?, ?)
		`, StatePending, StateAccepted, pmuid, token, recipient,
			StatePending, StateSent, StateDelivered, StateOpened, StateClicked, StateSpamComplaint, StateHardBounced, StateAccepted)
	}
}

func (s *Store) acceptRecoveredWork(token, recipient, pmuid string) cellar.ApplicationWork {
	return func(tx cellar.ApplicationTx) error {
		return tx.Exec(`
			UPDATE email_progress
			SET state = CASE WHEN state = ? THEN ? ELSE state END,
			    pmuid = COALESCE(pmuid, ?)
			WHERE idempotency_token = ? AND recipient = ? AND state IN (?, ?, ?, ?, ?, ?, ?, ?)
		`, StateRecoveryWaiting, StateAccepted, pmuid, token, recipient,
			StateRecoveryWaiting, StateSent, StateDelivered, StateOpened, StateClicked, StateSpamComplaint, StateHardBounced, StateAccepted)
	}
}

// marshalObject encodes a map as a JSON object, storing {} for an empty map.
func marshalObject(value any) (string, error) {
	if value == nil {
		return "{}", nil
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	if string(encoded) == "null" {
		return "{}", nil
	}
	return string(encoded), nil
}

func newMessageID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", fmt.Errorf("generate message ID: %w", err)
	}
	return hex.EncodeToString(value[:]), nil
}
