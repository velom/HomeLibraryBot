package storage

import (
	"errors"
	"strings"
)

var (
	ErrBookNotFound      = errors.New("book not found")
	ErrBookAlreadyExists = errors.New("book already exists")
)

// ValidateBookName rejects empty names without changing exact book identifiers.
func ValidateBookName(name string) error {
	if strings.TrimSpace(name) == "" {
		return errors.New("book name must not be empty")
	}
	return nil
}

// ValidateLabel rejects empty labels without changing their spelling or case.
func ValidateLabel(label string) error {
	if strings.TrimSpace(label) == "" {
		return errors.New("label must not be empty")
	}
	return nil
}
