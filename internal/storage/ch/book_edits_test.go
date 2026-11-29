package ch

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"library/internal/storage"
	"library/internal/storage/storagetest"
)

func TestClickHouseDB_BookEdits(t *testing.T) {
	storagetest.BookEdits(t, func(t *testing.T) storage.Storage {
		db, cleanup := setupTestDB(t)
		t.Cleanup(cleanup)
		return db
	})
}

type failingRenameConn struct {
	clickhouse.Conn
	failOn string
	err    error
}

func (c failingRenameConn) Exec(ctx context.Context, query string, args ...any) error {
	if strings.Contains(query, c.failOn) {
		return c.err
	}
	return c.Conn.Exec(ctx, query, args...)
}

func TestClickHouseDB_RenameFailureKeepsData(t *testing.T) {
	for _, tc := range []struct {
		stage       string
		query       string
		wantBooks   int
		wantHistory string
	}{
		{"copy book", "INSERT INTO books", 1, "Old"},
		{"reading history", "ALTER TABLE events", 2, "Old"},
		{"remove old book", "ALTER TABLE books", 2, "New"},
	} {
		t.Run(tc.stage, func(t *testing.T) {
			db, cleanup := setupTestDB(t)
			defer cleanup()
			ctx := context.Background()
			_, err := db.CreateBook(ctx, "Old")
			require.NoError(t, err)
			require.NoError(t, db.AddLabelToBook(ctx, "Old", "keep"))
			require.NoError(t, db.CreateEvent(ctx, time.Now(), "Old", "Alice"))
			failure := errors.New("injected database failure")
			db.conn = failingRenameConn{Conn: db.conn, failOn: tc.query, err: failure}
			err = db.RenameBook(ctx, "Old", "New")
			require.ErrorIs(t, err, failure)
			assert.Contains(t, err.Error(), tc.stage)
			books, err := db.ListReadableBooks(ctx)
			require.NoError(t, err)
			assert.Len(t, books, tc.wantBooks)
			for _, book := range books {
				assert.Equal(t, []string{"keep"}, book.Labels)
			}
			events, err := db.GetLastEvents(ctx, 10)
			require.NoError(t, err)
			require.Len(t, events, 1)
			assert.Equal(t, tc.wantHistory, events[0].BookName)
		})
	}
}

func TestClickHouseDB_RenameUnreadableBook(t *testing.T) {
	db, cleanup := setupTestDB(t)
	defer cleanup()
	ctx := context.Background()
	require.NoError(t, db.conn.Exec(ctx, `INSERT INTO books (name, is_readable, labels) VALUES ('Old', false, ['archive'])`))
	require.NoError(t, db.RenameBook(ctx, "Old", "New"))
	var readable bool
	var labels []string
	require.NoError(t, db.conn.QueryRow(ctx, `SELECT is_readable, labels FROM books WHERE name = 'New'`).Scan(&readable, &labels))
	assert.False(t, readable)
	assert.Equal(t, []string{"archive"}, labels)
	var count int32
	require.NoError(t, db.conn.QueryRow(ctx, `SELECT toInt32(count()) FROM books WHERE name = 'Old'`).Scan(&count))
	assert.Zero(t, count)
}
