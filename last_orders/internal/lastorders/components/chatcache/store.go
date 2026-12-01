package chatcache

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"last_orders/internal/lastorders/basestore"
)

type Store struct{ base *basestore.Store }

type ExpiredEntry struct{ ScopeType, ScopeID, Owner string }

func NewStore(base *basestore.Store) (*Store, error) {
	if base == nil || base.DB() == nil {
		return nil, fmt.Errorf("base store is required")
	}
	if _, err := base.DB().ExecContext(context.Background(), `
		CREATE TABLE IF NOT EXISTS chat_cache (
			scope_type TEXT NOT NULL,
			scope_id TEXT NOT NULL,
			owner_token TEXT NOT NULL,
			valid_until INTEGER NOT NULL,
			projection_json TEXT,
			generation TEXT NOT NULL DEFAULT '',
			sequence INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY(scope_type, scope_id)
		);
	`); err != nil {
		return nil, fmt.Errorf("create chat projection: %w", err)
	}
	return &Store{base: base}, nil
}

func (s *Store) Admit(ctx context.Context, scopeType, scopeID, owner string, validUntil time.Time) error {
	if scopeType == "" || scopeID == "" || owner == "" {
		return fmt.Errorf("chat scope and owner are required")
	}
	_, err := s.base.DB().ExecContext(ctx, `
		INSERT INTO chat_cache(scope_type, scope_id, owner_token, valid_until)
		VALUES(?, ?, ?, ?) ON CONFLICT(scope_type, scope_id) DO UPDATE SET
			owner_token=excluded.owner_token, valid_until=excluded.valid_until,
			projection_json=NULL, generation='', sequence=0
	`, scopeType, scopeID, owner, validUntil.UnixNano())
	if err != nil {
		return fmt.Errorf("record chat projection admission: %w", err)
	}
	return nil
}

func (s *Store) Apply(ctx context.Context, scopeType, scopeID, owner string, messages []Message, renewUntil *time.Time) (Snapshot, error) {
	if scopeType == "" || scopeID == "" || owner == "" {
		return Snapshot{}, fmt.Errorf("chat scope and owner are required")
	}
	if len(messages) > NewestLimit {
		messages = messages[len(messages)-NewestLimit:]
	}
	encoded, err := json.Marshal(messages)
	if err != nil {
		return Snapshot{}, err
	}
	tx, err := s.base.DB().BeginTx(ctx, nil)
	if err != nil {
		return Snapshot{}, err
	}
	defer tx.Rollback()
	var storedOwner, generation, oldJSON string
	var sequence int64
	err = tx.QueryRowContext(ctx, `SELECT owner_token, generation, sequence, COALESCE(projection_json,'') FROM chat_cache WHERE scope_type=? AND scope_id=?`, scopeType, scopeID).Scan(&storedOwner, &generation, &sequence, &oldJSON)
	if errors.Is(err, sql.ErrNoRows) || err == nil && storedOwner != owner {
		return Snapshot{}, ErrRetired
	}
	if err != nil {
		return Snapshot{}, err
	}
	if oldJSON != "" {
		var previous []Message
		if err := json.Unmarshal([]byte(oldJSON), &previous); err != nil {
			return Snapshot{}, err
		}
		if messagesEqual(previous, messages) {
			if renewUntil != nil {
				if _, err := tx.ExecContext(ctx, `UPDATE chat_cache SET valid_until=? WHERE scope_type=? AND scope_id=? AND owner_token=?`, renewUntil.UnixNano(), scopeType, scopeID, owner); err != nil {
					return Snapshot{}, err
				}
			}
			if err := tx.Commit(); err != nil {
				return Snapshot{}, err
			}
			return Snapshot{Messages: previous, Generation: generation, Sequence: sequence}, nil
		}
	}
	sequence, err = s.base.NextSequence(ctx, tx)
	if err != nil {
		return Snapshot{}, err
	}
	var sync basestore.SyncState
	sync, err = s.base.ReadSyncState(ctx, tx)
	if err != nil {
		return Snapshot{}, err
	}
	generation = sync.Generation
	if _, err := tx.ExecContext(ctx, `UPDATE chat_cache SET projection_json=?, generation=?, sequence=? WHERE scope_type=? AND scope_id=? AND owner_token=?`, string(encoded), generation, sequence, scopeType, scopeID, owner); err != nil {
		return Snapshot{}, err
	}
	if renewUntil != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE chat_cache SET valid_until=? WHERE scope_type=? AND scope_id=? AND owner_token=?`, renewUntil.UnixNano(), scopeType, scopeID, owner); err != nil {
			return Snapshot{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Snapshot{}, err
	}
	return Snapshot{Messages: messages, Generation: generation, Sequence: sequence}, nil
}

func (s *Store) Get(ctx context.Context, scopeType, scopeID, owner string) (Snapshot, error) {
	var storedOwner, generation, encoded string
	var sequence int64
	err := s.base.DB().QueryRowContext(ctx, `SELECT owner_token, generation, sequence, COALESCE(projection_json,'') FROM chat_cache WHERE scope_type=? AND scope_id=?`, scopeType, scopeID).Scan(&storedOwner, &generation, &sequence, &encoded)
	if errors.Is(err, sql.ErrNoRows) || err == nil && storedOwner != owner {
		return Snapshot{}, ErrRetired
	}
	if err != nil {
		return Snapshot{}, err
	}
	if encoded == "" {
		return Snapshot{}, ErrUnavailable
	}
	var messages []Message
	if err := json.Unmarshal([]byte(encoded), &messages); err != nil {
		return Snapshot{}, err
	}
	return Snapshot{Messages: messages, Generation: generation, Sequence: sequence}, nil
}

func (s *Store) Renew(ctx context.Context, scopeType, scopeID, owner string, validUntil time.Time) error {
	result, err := s.base.DB().ExecContext(ctx, `UPDATE chat_cache SET valid_until=? WHERE scope_type=? AND scope_id=? AND owner_token=?`, validUntil.UnixNano(), scopeType, scopeID, owner)
	if err != nil {
		return err
	}
	count, _ := result.RowsAffected()
	if count == 0 {
		return ErrRetired
	}
	return nil
}

func (s *Store) Expired(ctx context.Context, now time.Time) ([]ExpiredEntry, error) {
	rows, err := s.base.DB().QueryContext(ctx, `SELECT scope_type,scope_id,owner_token FROM chat_cache WHERE valid_until<=?`, now.UnixNano())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var entries []ExpiredEntry
	for rows.Next() {
		var e ExpiredEntry
		if err := rows.Scan(&e.ScopeType, &e.ScopeID, &e.Owner); err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}

func (s *Store) DeleteIfOwner(ctx context.Context, scopeType, scopeID, owner string) error {
	_, err := s.base.DB().ExecContext(ctx, `DELETE FROM chat_cache WHERE scope_type=? AND scope_id=? AND owner_token=?`, scopeType, scopeID, owner)
	return err
}

func messagesEqual(left, right []Message) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i].ID != right[i].ID || left[i].Text != right[i].Text || left[i].AuthorUserID != right[i].AuthorUserID || left[i].DisplayName != right[i].DisplayName || !left[i].CreatedAt.Equal(right[i].CreatedAt) {
			return false
		}
	}
	return true
}
