// Package storagetest contains behavior checks shared by storage implementations.
package storagetest

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"library/internal/models"
	"library/internal/storage"
)

// BookEdits verifies the same mutation contract against real and in-memory stores.
// Each factory call must return an empty database and register its cleanup.
func BookEdits(t *testing.T, newDB func(*testing.T) storage.Storage) {
	t.Helper()
	ctx := context.Background()
	const oldName = "Хобит 'первая книга'"
	const newName = "Хоббит 'первая книга'"
	createBook := func(t *testing.T, db storage.Storage, name string) {
		t.Helper()
		_, err := db.CreateBook(ctx, name)
		require.NoError(t, err)
	}

	t.Run("rename preserves book and complete history", func(t *testing.T) {
		db := newDB(t)
		createBook(t, db, oldName)
		createBook(t, db, "Other")
		require.NoError(t, db.AddLabelToBook(ctx, oldName, "Фэнтези"))
		require.NoError(t, db.AddLabelToBook(ctx, oldName, "Сами"))
		date := time.Date(2026, 1, 2, 18, 0, 0, 0, time.UTC)
		require.NoError(t, db.CreateEvent(ctx, date, oldName, "Alice"))
		require.NoError(t, db.CreateEvent(ctx, date.Add(time.Hour), oldName, "Bob"))
		require.NoError(t, db.CreateEvent(ctx, date.Add(2*time.Hour), "Other", "Alice"))
		before, err := db.GetLastEvents(ctx, 10)
		require.NoError(t, err)

		require.NoError(t, db.RenameBook(ctx, oldName, newName))
		books, err := db.GetBooksByLabel(ctx, "Фэнтези")
		require.NoError(t, err)
		require.Len(t, books, 1)
		assert.Equal(t, models.Book{Name: newName, IsReadable: true, Labels: []string{"Фэнтези", "Сами"}}, books[0])
		books, err = db.ListReadableBooks(ctx)
		require.NoError(t, err)
		require.Len(t, books, 2)
		for _, book := range books {
			assert.NotEqual(t, oldName, book.Name)
		}
		for i := range before {
			if before[i].BookName == oldName {
				before[i].BookName = newName
			}
		}
		after, err := db.GetLastEvents(ctx, 10)
		require.NoError(t, err)
		assert.Equal(t, before, after)
		stats, err := db.GetTopBooks(ctx, 10, date.Add(-time.Hour), date.Add(3*time.Hour), "Alice")
		require.NoError(t, err)
		assert.ElementsMatch(t, []models.BookStat{{BookName: newName, ReadCount: 1}, {BookName: "Other", ReadCount: 1}}, stats)
		assert.ErrorIs(t, db.CreateEvent(ctx, date, oldName, "Alice"), storage.ErrBookNotFound)
		require.NoError(t, db.CreateEvent(ctx, date, newName, "Alice"))
	})

	t.Run("rename validates names and collisions without changing data", func(t *testing.T) {
		db := newDB(t)
		createBook(t, db, oldName)
		createBook(t, db, "Other")
		before, err := db.ListReadableBooks(ctx)
		require.NoError(t, err)
		assert.ErrorIs(t, db.RenameBook(ctx, oldName, "Other"), storage.ErrBookAlreadyExists)
		assert.ErrorIs(t, db.RenameBook(ctx, "Missing", newName), storage.ErrBookNotFound)
		assert.ErrorIs(t, db.RenameBook(ctx, "Missing", "Missing"), storage.ErrBookNotFound)
		for _, names := range [][2]string{{"", newName}, {" \t", newName}, {oldName, ""}, {oldName, " \n"}} {
			assert.Error(t, db.RenameBook(ctx, names[0], names[1]))
		}
		require.NoError(t, db.RenameBook(ctx, oldName, oldName))
		after, err := db.ListReadableBooks(ctx)
		require.NoError(t, err)
		assert.Equal(t, before, after)
		// Books without reading events can also be renamed.
		require.NoError(t, db.RenameBook(ctx, oldName, newName))
		require.NoError(t, db.RenameBook(ctx, newName, oldName))
	})

	t.Run("label changes are exact local and idempotent", func(t *testing.T) {
		db := newDB(t)
		createBook(t, db, oldName)
		createBook(t, db, "Other")
		const label = "Детские 'сказки'"
		require.NoError(t, db.AddLabelToBook(ctx, oldName, label))
		require.NoError(t, db.AddLabelToBook(ctx, oldName, "Сами"))
		require.NoError(t, db.AddLabelToBook(ctx, oldName, label))
		require.NoError(t, db.AddLabelToBook(ctx, "Other", label))
		books, err := db.GetBooksByLabel(ctx, "Сами")
		require.NoError(t, err)
		require.Len(t, books, 1)
		assert.ElementsMatch(t, []string{label, "Сами"}, books[0].Labels)

		require.NoError(t, db.RemoveLabelFromBook(ctx, oldName, label))
		require.NoError(t, db.RemoveLabelFromBook(ctx, oldName, label))
		require.NoError(t, db.RemoveLabelFromBook(ctx, oldName, "сами"))
		books, err = db.GetBooksByLabel(ctx, "Сами")
		require.NoError(t, err)
		require.Len(t, books, 1)
		assert.Equal(t, []string{"Сами"}, books[0].Labels)
		books, err = db.GetBooksByLabel(ctx, label)
		require.NoError(t, err)
		require.Len(t, books, 1)
		assert.Equal(t, "Other", books[0].Name)
		require.NoError(t, db.RemoveLabelFromBook(ctx, "Other", label))
		labels, err := db.GetAllLabels(ctx)
		require.NoError(t, err)
		assert.Equal(t, []string{"Сами"}, labels)
		require.NoError(t, db.RemoveLabelFromBook(ctx, oldName, "Сами"))
		labels, err = db.GetAllLabels(ctx)
		require.NoError(t, err)
		assert.Empty(t, labels)
	})

	t.Run("invalid label changes leave books unchanged", func(t *testing.T) {
		db := newDB(t)
		createBook(t, db, oldName)
		before, err := db.ListReadableBooks(ctx)
		require.NoError(t, err)
		for _, change := range []func(context.Context, string, string) error{db.AddLabelToBook, db.RemoveLabelFromBook} {
			assert.ErrorIs(t, change(ctx, "Missing", "label"), storage.ErrBookNotFound)
			assert.Error(t, change(ctx, "", "label"))
			assert.Error(t, change(ctx, oldName, ""))
			assert.Error(t, change(ctx, oldName, " \t"))
		}
		after, err := db.ListReadableBooks(ctx)
		require.NoError(t, err)
		assert.Equal(t, before, after)
	})

	t.Run("concurrent renames cannot duplicate a book", func(t *testing.T) {
		db := newDB(t)
		createBook(t, db, oldName)
		start := make(chan struct{})
		results := make(chan error, 2)
		var workers sync.WaitGroup
		for _, name := range []string{newName, "Another name"} {
			workers.Go(func() {
				<-start
				results <- db.RenameBook(ctx, oldName, name)
			})
		}
		close(start)
		workers.Wait()
		close(results)
		successes := 0
		for err := range results {
			if err == nil {
				successes++
			} else {
				assert.ErrorIs(t, err, storage.ErrBookNotFound)
			}
		}
		assert.Equal(t, 1, successes)
		books, err := db.ListReadableBooks(ctx)
		require.NoError(t, err)
		require.Len(t, books, 1)
		assert.NotEqual(t, oldName, books[0].Name)
	})
}
