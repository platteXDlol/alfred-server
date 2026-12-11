// Package device stores rooms and devices and pairs new devices.
package device

import (
	"database/sql"
	"errors"
	"sync"
	"time"
)

// ErrNotFound means no room or device has the given id.
var ErrNotFound = errors.New("not found")

// Store keeps rooms and devices in the database and the open pairing code in memory.
type Store struct {
	db  *sql.DB
	now func() time.Time

	mu   sync.Mutex
	code pairingCode
}

// NewStore returns a Store.
func NewStore(db *sql.DB) *Store {
	return &Store{db: db, now: time.Now}
}

// affected maps "no row changed" to ErrNotFound.
func affected(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return ErrNotFound
	}
	return err
}
