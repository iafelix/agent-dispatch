// Package outbox records external writes so they are idempotent and recoverable.
package outbox

import "database/sql"

// Item is a pending external write.
type Item struct {
	Key     string
	Kind    string
	Payload string
}

// Outbox stores pending external writes.
type Outbox struct{ db *sql.DB }

// New returns an Outbox over db.
func New(db *sql.DB) *Outbox { return &Outbox{db: db} }

// Enqueue records a write inside the caller's transaction, so it commits with
// the state change that caused it. It reports false if the key already exists.
func (o *Outbox) Enqueue(tx *sql.Tx, key, kind, payload string) (bool, error) {
	res, err := tx.Exec(
		`INSERT INTO outbox(idempotency_key, kind, payload) VALUES (?, ?, ?) ON CONFLICT DO NOTHING`,
		key, kind, payload)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// Pending lists writes not yet confirmed, oldest first.
func (o *Outbox) Pending() ([]Item, error) {
	rows, err := o.db.Query(
		`SELECT idempotency_key, kind, payload FROM outbox WHERE status = 'pending' ORDER BY created_at, rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []Item
	for rows.Next() {
		var it Item
		if err := rows.Scan(&it.Key, &it.Kind, &it.Payload); err != nil {
			return nil, err
		}
		items = append(items, it)
	}
	return items, rows.Err()
}

// MarkDone confirms that the external write happened or was adopted.
func (o *Outbox) MarkDone(key string) error {
	_, err := o.db.Exec(`UPDATE outbox SET status = 'done' WHERE idempotency_key = ?`, key)
	return err
}
