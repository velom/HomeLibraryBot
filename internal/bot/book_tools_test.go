package bot

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"library/internal/llm"
	"library/internal/storage"
)

func TestBookToolsEditData(t *testing.T) {
	b, db := newTestBot(t)
	ctx := context.Background()
	require.NoError(t, db.CreateEvent(ctx, time.Now(), "The Hobbit", "Alice"))
	assert.NotContains(t, b.executeTool(ctx, "add_label_to_book", `{"book":"The Hobbit","label":"Фэнтези"}`), "error:")
	assert.NotContains(t, b.executeTool(ctx, "rename_book", `{"book":"The Hobbit","new_name":"Хоббит"}`), "error:")
	books, err := db.GetBooksByLabel(ctx, "Фэнтези")
	require.NoError(t, err)
	require.Len(t, books, 1)
	assert.Equal(t, "Хоббит", books[0].Name)
	events, err := db.GetLastEvents(ctx, 10)
	require.NoError(t, err)
	require.Len(t, events, 1)
	assert.Equal(t, "Хоббит", events[0].BookName)
	assert.NotContains(t, b.executeTool(ctx, "remove_label_from_book", `{"book":"Хоббит","label":"Фэнтези"}`), "error:")
	books, err = db.GetBooksByLabel(ctx, "Фэнтези")
	require.NoError(t, err)
	assert.Empty(t, books)
}

func TestBookToolsRejectInvalidArgumentsWithoutChangingData(t *testing.T) {
	b, db := newTestBot(t)
	ctx := context.Background()
	before, err := db.ListReadableBooks(ctx)
	require.NoError(t, err)
	for _, tool := range []string{"rename_book", "add_label_to_book", "remove_label_from_book"} {
		field := "label"
		if tool == "rename_book" {
			field = "new_name"
		}
		t.Run(tool, func(t *testing.T) {
			for _, args := range []string{"", "null", "{}", "[", "[]"} {
				assert.True(t, strings.HasPrefix(b.executeTool(ctx, tool, args), "error:"), args)
			}
			for _, invalid := range []any{nil, "", " \t", 42, true, []string{"x"}} {
				for _, args := range []map[string]any{
					{"book": invalid, field: "new value"},
					{"book": "The Hobbit", field: invalid},
				} {
					raw, err := json.Marshal(args)
					require.NoError(t, err)
					assert.True(t, strings.HasPrefix(b.executeTool(ctx, tool, string(raw)), "error:"), string(raw))
				}
			}
			for _, unknown := range []string{"Missing", "hobbit", "the hobbit"} {
				raw, err := json.Marshal(map[string]string{"book": unknown, field: "new value"})
				require.NoError(t, err)
				assert.Contains(t, b.executeTool(ctx, tool, string(raw)), "error: book not found")
			}
		})
	}
	assert.Contains(t, b.executeTool(ctx, "rename_book", `{"book":"The Hobbit","new_name":"Matilda"}`), "error: book already exists")
	after, err := db.ListReadableBooks(ctx)
	require.NoError(t, err)
	assert.Equal(t, before, after)
}

type failingBookEdits struct{ storage.Storage }

func (failingBookEdits) RenameBook(context.Context, string, string) error {
	return errors.New("database unavailable")
}
func (failingBookEdits) AddLabelToBook(context.Context, string, string) error {
	return errors.New("database unavailable")
}
func (failingBookEdits) RemoveLabelFromBook(context.Context, string, string) error {
	return errors.New("database unavailable")
}

func TestBookToolsReportStorageErrors(t *testing.T) {
	b, db := newTestBot(t)
	b.db = failingBookEdits{db}
	for _, tool := range []string{"rename_book", "add_label_to_book", "remove_label_from_book"} {
		assert.Equal(t, "error: database unavailable", b.executeTool(context.Background(), tool,
			`{"book":"The Hobbit","new_name":"Хоббит","label":"Фэнтези"}`))
	}
}

func TestRunAskWithBookEdits(t *testing.T) {
	responses := []string{
		`{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"add","type":"function","function":{"name":"add_label_to_book","arguments":"{\"book\":\"Dune\",\"label\":\"sci-fi\"}"}}]}}]}`,
		`{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"rename","type":"function","function":{"name":"rename_book","arguments":"{\"book\":\"Dune\",\"new_name\":\"Дюна\"}"}}]}}]}`,
		`{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"remove","type":"function","function":{"name":"remove_label_from_book","arguments":"{\"book\":\"Дюна\",\"label\":\"sci-fi\"}"}}]}}]}`,
		`{"choices":[{"message":{"role":"assistant","content":"Готово."}}]}`,
	}
	b, _ := newAskTestBot(t, func(call int) string { return responses[call-1] })
	answer, history, err := b.runAskWithTools(context.Background(), []llm.Message{{Role: "user", Content: "Измени книгу"}}, b.askTraceAttrs(42, "edits"))
	require.NoError(t, err)
	assert.Equal(t, "Готово.", answer)
	var results []string
	for _, message := range history {
		if message.Role == "tool" {
			assert.NotContains(t, message.Content, "error:")
			results = append(results, message.ToolCallID)
		}
	}
	assert.Equal(t, []string{"add", "rename", "remove"}, results)
	books, err := b.db.ListReadableBooks(context.Background())
	require.NoError(t, err)
	found := false
	for _, book := range books {
		assert.NotEqual(t, "Dune", book.Name)
		if book.Name == "Дюна" {
			found = true
			assert.Empty(t, book.Labels)
		}
	}
	assert.True(t, found)
}

func TestBookToolsSchemas(t *testing.T) {
	for tool, fields := range map[string][]string{
		"rename_book":            {"book", "new_name"},
		"add_label_to_book":      {"book", "label"},
		"remove_label_from_book": {"book", "label"},
	} {
		found := false
		for _, candidate := range askTools {
			if candidate.Function.Name != tool {
				continue
			}
			found = true
			var schema struct {
				Required   []string `json:"required"`
				Properties map[string]struct {
					Type string `json:"type"`
				} `json:"properties"`
			}
			require.NoError(t, json.Unmarshal(candidate.Function.Parameters, &schema))
			assert.ElementsMatch(t, fields, schema.Required)
			for _, field := range fields {
				assert.Equal(t, "string", schema.Properties[field].Type)
			}
		}
		assert.True(t, found, tool)
	}
}
