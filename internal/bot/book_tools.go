package bot

import (
	"context"
	"fmt"
	"strings"
)

// requiredStringArg never coerces missing or wrongly typed mutation arguments.
func requiredStringArg(args map[string]any, key string) (string, error) {
	value, ok := args[key].(string)
	if !ok || strings.TrimSpace(value) == "" {
		return "", fmt.Errorf("%s must be a non-empty string", key)
	}
	return value, nil
}

func (b *Bot) toolEditBook(ctx context.Context, name string, args map[string]any) string {
	book, err := requiredStringArg(args, "book")
	if err != nil {
		return fmt.Sprintf("error: %v", err)
	}
	if name == "rename_book" {
		newName, err := requiredStringArg(args, "new_name")
		if err != nil {
			return fmt.Sprintf("error: %v", err)
		}
		if err := b.db.RenameBook(ctx, book, newName); err != nil {
			return fmt.Sprintf("error: %v", err)
		}
		return fmt.Sprintf("Книга «%s» переименована в «%s».", book, newName)
	}

	label, err := requiredStringArg(args, "label")
	if err != nil {
		return fmt.Sprintf("error: %v", err)
	}
	if name == "add_label_to_book" {
		if err := b.db.AddLabelToBook(ctx, book, label); err != nil {
			return fmt.Sprintf("error: %v", err)
		}
		return fmt.Sprintf("У книги «%s» есть метка «%s».", book, label)
	}
	if err := b.db.RemoveLabelFromBook(ctx, book, label); err != nil {
		return fmt.Sprintf("error: %v", err)
	}
	return fmt.Sprintf("У книги «%s» нет метки «%s».", book, label)
}
