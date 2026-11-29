package ch

import (
	"context"
	"fmt"

	"library/internal/storage"
)

func (db *ClickHouseDB) bookExists(ctx context.Context, name string) (bool, error) {
	var count int32
	if err := db.conn.QueryRow(ctx, `SELECT toInt32(count()) FROM books WHERE name = ?`, name).Scan(&count); err != nil {
		return false, fmt.Errorf("failed to look up book: %w", err)
	}
	return count > 0, nil
}

func (db *ClickHouseDB) requireBook(ctx context.Context, name string) error {
	if err := storage.ValidateBookName(name); err != nil {
		return err
	}
	exists, err := db.bookExists(ctx, name)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("%w: %q", storage.ErrBookNotFound, name)
	}
	return nil
}

// RenameBook copies the book because name is the books table's sorting key,
// which ClickHouse cannot UPDATE. Mutations finish before success is reported.
// ClickHouse has no transaction spanning these statements: on a failure after
// the copy, keep both records and report the stage rather than risk data loss.
// The mutex coordinates this instance only, not external database writers.
func (db *ClickHouseDB) RenameBook(ctx context.Context, oldName, newName string) error {
	db.writeMu.Lock()
	defer db.writeMu.Unlock()

	if err := storage.ValidateBookName(newName); err != nil {
		return err
	}
	if err := db.requireBook(ctx, oldName); err != nil {
		return err
	}
	if oldName == newName {
		return nil
	}
	exists, err := db.bookExists(ctx, newName)
	if err != nil {
		return err
	}
	if exists {
		return fmt.Errorf("%w: %q", storage.ErrBookAlreadyExists, newName)
	}

	if err := db.conn.Exec(ctx, `
		INSERT INTO books (name, is_readable, labels)
		SELECT ?, is_readable, labels FROM books WHERE name = ?`, newName, oldName); err != nil {
		return fmt.Errorf("failed to copy book for rename: %w", err)
	}
	// events does not have the settings required for lightweight UPDATE.
	if err := db.conn.Exec(ctx, `
		ALTER TABLE events UPDATE book_name = ? WHERE book_name = ?
		SETTINGS mutations_sync = 2`, newName, oldName); err != nil {
		return fmt.Errorf("rename incomplete (%q -> %q): new book copied, failed to update reading history: %w", oldName, newName, err)
	}
	if err := db.conn.Exec(ctx, `
		ALTER TABLE books DELETE WHERE name = ? SETTINGS mutations_sync = 2`, oldName); err != nil {
		return fmt.Errorf("rename incomplete (%q -> %q): history updated, failed to remove old book: %w", oldName, newName, err)
	}
	return nil
}

// RemoveLabelFromBook leaves other labels intact; an absent label is a no-op.
func (db *ClickHouseDB) RemoveLabelFromBook(ctx context.Context, bookName, label string) error {
	db.writeMu.Lock()
	defer db.writeMu.Unlock()

	if err := storage.ValidateLabel(label); err != nil {
		return err
	}
	if err := db.requireBook(ctx, bookName); err != nil {
		return err
	}
	if err := db.conn.Exec(ctx, `
		UPDATE books SET labels = arrayFilter(item -> item != ?, labels)
		WHERE name = ?`, label, bookName); err != nil {
		return fmt.Errorf("failed to remove label from book: %w", err)
	}
	return nil
}
