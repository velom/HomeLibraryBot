package stubs

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"library/internal/models"
	"library/internal/storage"
	"library/internal/storage/storagetest"
)

func TestMockDB_BookEdits(t *testing.T) {
	storagetest.BookEdits(t, func(t *testing.T) storage.Storage { return NewMockDB() })
}

func TestMockDB_RenameUnreadableBook(t *testing.T) {
	db := NewMockDB()
	db.books["Old"] = models.Book{Name: "Old", IsReadable: false, Labels: []string{"archive"}}
	require.NoError(t, db.RenameBook(context.Background(), "Old", "New"))
	assert.Equal(t, models.Book{Name: "New", IsReadable: false, Labels: []string{"archive"}}, db.books["New"])
	assert.NotContains(t, db.books, "Old")
}
