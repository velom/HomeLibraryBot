package stubs

import (
	"context"
	"fmt"
	"library/internal/models"
	"library/internal/storage"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// MockDB is an in-memory implementation of the Database interface for testing
type MockDB struct {
	mu           sync.RWMutex
	books        map[string]models.Book
	participants map[string]models.Participant
	events       []models.Event
}

// NewMockDB creates a new mock database
func NewMockDB() *MockDB {
	return &MockDB{
		books:        make(map[string]models.Book),
		participants: make(map[string]models.Participant),
		events:       make([]models.Event, 0),
	}
}

// Initialize sets up default participants and books for testing
func (m *MockDB) Initialize(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	// Add default test participants
	m.participants["Alice"] = models.Participant{
		Name:     "Alice",
		IsParent: false,
	}
	m.participants["Bob"] = models.Participant{
		Name:     "Bob",
		IsParent: false,
	}
	m.participants["Mom"] = models.Participant{
		Name:     "Mom",
		IsParent: true,
	}
	m.participants["Dad"] = models.Participant{
		Name:     "Dad",
		IsParent: true,
	}

	// Add default test books
	testBooks := []string{
		"Harry Potter and the Philosopher's Stone",
		"The Hobbit",
		"Charlotte's Web",
		"The Cat in the Hat",
		"Where the Wild Things Are",
		"Green Eggs and Ham",
		"The Very Hungry Caterpillar",
		"Goodnight Moon",
		"Matilda",
		"Charlie and the Chocolate Factory",
	}

	for _, bookName := range testBooks {
		m.books[bookName] = models.Book{
			Name:       bookName,
			IsReadable: true,
			Labels:     []string{},
		}
	}

	return nil
}

// CreateBook creates a new book and returns the book name as identifier
func (m *MockDB) CreateBook(ctx context.Context, name string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.books[name] = models.Book{
		Name:       name,
		IsReadable: true,
		Labels:     []string{},
	}
	return name, nil
}

// ListReadableBooks returns all readable books
func (m *MockDB) ListReadableBooks(ctx context.Context) ([]models.Book, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var books []models.Book
	for _, book := range m.books {
		if book.IsReadable {
			books = append(books, book)
		}
	}

	// Sort by name
	sort.Slice(books, func(i, j int) bool {
		return books[i].Name < books[j].Name
	})

	return books, nil
}

// AddLabelToBook adds a label to a book's labels array
func (m *MockDB) AddLabelToBook(ctx context.Context, bookName string, label string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := storage.ValidateBookName(bookName); err != nil {
		return err
	}
	if err := storage.ValidateLabel(label); err != nil {
		return err
	}
	book, exists := m.books[bookName]
	if !exists {
		return fmt.Errorf("%w: %q", storage.ErrBookNotFound, bookName)
	}

	// Check if label already exists
	for _, existingLabel := range book.Labels {
		if existingLabel == label {
			return nil // Label already exists
		}
	}

	// Add label
	book.Labels = append(book.Labels, label)
	m.books[bookName] = book

	return nil
}

// RenameBook changes the identifier and every reading event under the same lock.
func (m *MockDB) RenameBook(ctx context.Context, oldName, newName string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := storage.ValidateBookName(oldName); err != nil {
		return err
	}
	if err := storage.ValidateBookName(newName); err != nil {
		return err
	}
	book, exists := m.books[oldName]
	if !exists {
		return fmt.Errorf("%w: %q", storage.ErrBookNotFound, oldName)
	}
	if oldName == newName {
		return nil
	}
	if _, exists := m.books[newName]; exists {
		return fmt.Errorf("%w: %q", storage.ErrBookAlreadyExists, newName)
	}
	book.Name = newName
	m.books[newName] = book
	delete(m.books, oldName)
	for i := range m.events {
		if m.events[i].BookName == oldName {
			m.events[i].BookName = newName
		}
	}
	return nil
}

// RemoveLabelFromBook removes only the requested label, if present.
func (m *MockDB) RemoveLabelFromBook(ctx context.Context, bookName, label string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := storage.ValidateBookName(bookName); err != nil {
		return err
	}
	if err := storage.ValidateLabel(label); err != nil {
		return err
	}
	book, exists := m.books[bookName]
	if !exists {
		return fmt.Errorf("%w: %q", storage.ErrBookNotFound, bookName)
	}
	// Clone first so slices returned by earlier reads remain unchanged.
	book.Labels = slices.DeleteFunc(slices.Clone(book.Labels), func(item string) bool { return item == label })
	m.books[bookName] = book
	return nil
}

// GetBooksWithoutLabel returns books that don't have the specified label
func (m *MockDB) GetBooksWithoutLabel(ctx context.Context, label string) ([]models.Book, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var books []models.Book
	for _, book := range m.books {
		if !book.IsReadable {
			continue
		}

		// Check if book has the label
		hasLabel := false
		for _, bookLabel := range book.Labels {
			if bookLabel == label {
				hasLabel = true
				break
			}
		}

		// Add book if it doesn't have the label
		if !hasLabel {
			books = append(books, book)
		}
	}

	// Sort by name
	sort.Slice(books, func(i, j int) bool {
		return books[i].Name < books[j].Name
	})

	return books, nil
}

// GetBooksByLabel returns books that have the specified label
func (m *MockDB) GetBooksByLabel(ctx context.Context, label string) ([]models.Book, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var books []models.Book
	for _, book := range m.books {
		if !book.IsReadable {
			continue
		}

		for _, bookLabel := range book.Labels {
			if bookLabel == label {
				books = append(books, book)
				break
			}
		}
	}

	// Sort by name
	sort.Slice(books, func(i, j int) bool {
		return books[i].Name < books[j].Name
	})

	return books, nil
}

// GetAllLabels returns all unique labels across all books
func (m *MockDB) GetAllLabels(ctx context.Context) ([]string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	labelSet := make(map[string]bool)
	for _, book := range m.books {
		for _, label := range book.Labels {
			labelSet[label] = true
		}
	}

	var labels []string
	for label := range labelSet {
		labels = append(labels, label)
	}

	// Sort alphabetically
	sort.Strings(labels)

	return labels, nil
}

// ListParticipants returns all participants
func (m *MockDB) ListParticipants(ctx context.Context) ([]models.Participant, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var participants []models.Participant
	for _, p := range m.participants {
		participants = append(participants, p)
	}

	// Sort by name
	sort.Slice(participants, func(i, j int) bool {
		return participants[i].Name < participants[j].Name
	})

	return participants, nil
}

// CreateEvent creates a new reading event
func (m *MockDB) CreateEvent(ctx context.Context, date time.Time, bookName, participantName string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.books[bookName]; !exists {
		return fmt.Errorf("%w: %q", storage.ErrBookNotFound, bookName)
	}

	m.events = append(m.events, models.Event{
		Date:            date,
		BookName:        bookName,
		ParticipantName: participantName,
	})

	return nil
}

// GetLastEvents returns the last N events
func (m *MockDB) GetLastEvents(ctx context.Context, limit int) ([]models.Event, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	// Sort events by date descending
	sortedEvents := make([]models.Event, len(m.events))
	copy(sortedEvents, m.events)
	sort.Slice(sortedEvents, func(i, j int) bool {
		return sortedEvents[i].Date.After(sortedEvents[j].Date)
	})

	if limit > len(sortedEvents) {
		limit = len(sortedEvents)
	}

	return sortedEvents[:limit], nil
}

func (m *MockDB) GetLastEventsFiltered(ctx context.Context, limit int, since, until time.Time, participant string) ([]models.Event, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	sortedEvents := make([]models.Event, len(m.events))
	copy(sortedEvents, m.events)
	sort.Slice(sortedEvents, func(i, j int) bool {
		return sortedEvents[i].Date.After(sortedEvents[j].Date)
	})

	var filtered []models.Event
	for _, e := range sortedEvents {
		if !since.IsZero() && e.Date.Before(since) {
			continue
		}
		if !until.IsZero() && e.Date.After(until) {
			continue
		}
		if participant != "" && !strings.EqualFold(strings.TrimSpace(e.ParticipantName), strings.TrimSpace(participant)) {
			continue
		}
		filtered = append(filtered, e)
		if len(filtered) >= limit {
			break
		}
	}

	return filtered, nil
}

// GetTopBooks returns top N books by read count within the specified time period
// If participantName is empty, returns statistics for all children (IsParent=false)
// If participantName is provided, returns statistics only for that participant
func (m *MockDB) GetTopBooks(ctx context.Context, limit int, startDate, endDate time.Time, participantName string) ([]models.BookStat, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	// Count books
	bookCounts := make(map[string]int)

	for _, event := range m.events {
		// Filter by date range
		if event.Date.Before(startDate) || event.Date.After(endDate) {
			continue
		}

		// Filter by participant
		if participantName != "" {
			// Specific participant
			if event.ParticipantName != participantName {
				continue
			}
		} else {
			// All children (not parents)
			participant, exists := m.participants[event.ParticipantName]
			if !exists || participant.IsParent {
				continue
			}
		}

		bookCounts[event.BookName]++
	}

	// Convert to slice
	var stats []models.BookStat
	for bookName, count := range bookCounts {
		stats = append(stats, models.BookStat{
			BookName:  bookName,
			ReadCount: count,
		})
	}

	// Sort by count descending, then by name
	sort.Slice(stats, func(i, j int) bool {
		if stats[i].ReadCount != stats[j].ReadCount {
			return stats[i].ReadCount > stats[j].ReadCount
		}
		return stats[i].BookName < stats[j].BookName
	})

	// Limit results
	if limit > 0 && limit < len(stats) {
		stats = stats[:limit]
	}

	return stats, nil
}

// GetRarelyReadBooks returns books ordered by how long ago they were last read
// If childrenOnly is true, only considers reads by children (IsParent=false)
// If childrenOnly is false, considers reads by all participants
// If label is not empty, only returns books with that label
// Books never read are included with DaysSinceLastRead=-1
func (m *MockDB) GetRarelyReadBooks(ctx context.Context, limit int, childrenOnly bool, label string, excludeLabels []string) ([]models.RareBookStat, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	// Map to track last read date for each book
	lastReadDates := make(map[string]time.Time)

	// Find last read date for each book
	for _, event := range m.events {
		// Filter by participant type if needed
		if childrenOnly {
			participant, exists := m.participants[event.ParticipantName]
			if !exists || participant.IsParent {
				continue
			}
		}

		// Update last read date if this event is more recent
		if lastDate, exists := lastReadDates[event.BookName]; !exists || event.Date.After(lastDate) {
			lastReadDates[event.BookName] = event.Date
		}
	}

	// Build result list
	var stats []models.RareBookStat
	now := time.Now()

	for _, book := range m.books {
		if !book.IsReadable {
			continue
		}

		// Filter by label if specified
		if label != "" {
			hasLabel := false
			for _, bookLabel := range book.Labels {
				if bookLabel == label {
					hasLabel = true
					break
				}
			}
			if !hasLabel {
				continue
			}
		}

		// Exclude books with any of the excluded labels
		if len(excludeLabels) > 0 {
			excluded := false
			for _, bookLabel := range book.Labels {
				for _, excl := range excludeLabels {
					if bookLabel == excl {
						excluded = true
						break
					}
				}
				if excluded {
					break
				}
			}
			if excluded {
				continue
			}
		}

		var stat models.RareBookStat
		stat.BookName = book.Name

		if lastDate, hasBeenRead := lastReadDates[book.Name]; hasBeenRead {
			stat.LastReadDate = &lastDate
			stat.DaysSinceLastRead = int(now.Sub(lastDate).Hours() / 24)
		} else {
			stat.LastReadDate = nil
			stat.DaysSinceLastRead = -1
		}

		stats = append(stats, stat)
	}

	// Sort: never read first (DaysSinceLastRead=-1), then by days descending, then by name
	sort.Slice(stats, func(i, j int) bool {
		if stats[i].DaysSinceLastRead == -1 && stats[j].DaysSinceLastRead != -1 {
			return false // never read books go last
		}
		if stats[i].DaysSinceLastRead != -1 && stats[j].DaysSinceLastRead == -1 {
			return true
		}
		if stats[i].DaysSinceLastRead != stats[j].DaysSinceLastRead {
			return stats[i].DaysSinceLastRead > stats[j].DaysSinceLastRead
		}
		return stats[i].BookName < stats[j].BookName
	})

	// Apply limit
	if limit > 0 && limit < len(stats) {
		stats = stats[:limit]
	}

	return stats, nil
}

func (m *MockDB) sortedParticipants() []models.Participant {
	var participants []models.Participant
	for _, p := range m.participants {
		participants = append(participants, p)
	}
	sort.Slice(participants, func(i, j int) bool {
		return participants[i].Name < participants[j].Name
	})
	return participants
}

func (m *MockDB) GetDetailedBookStats(ctx context.Context, startDate, endDate time.Time, bookName, participantName string) ([]models.DetailedBookStat, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	type key struct{ book, participant string }
	counts := make(map[key]int)
	lastDates := make(map[key]time.Time)

	for _, event := range m.events {
		if !startDate.IsZero() && event.Date.Before(startDate) {
			continue
		}
		if !endDate.IsZero() && event.Date.After(endDate) {
			continue
		}
		k := key{event.BookName, event.ParticipantName}
		counts[k]++
		if d, ok := lastDates[k]; !ok || event.Date.After(d) {
			lastDates[k] = event.Date
		}
	}

	var stats []models.DetailedBookStat
	for _, book := range m.books {
		if !book.IsReadable {
			continue
		}
		if bookName != "" && book.Name != bookName {
			continue
		}
		for _, p := range m.sortedParticipants() {
			if participantName != "" && p.Name != participantName {
				continue
			}
			k := key{book.Name, p.Name}
			stat := models.DetailedBookStat{
				BookName:        book.Name,
				ParticipantName: p.Name,
				ReadCount:       counts[k],
			}
			if d, ok := lastDates[k]; ok {
				dateCopy := d
				stat.LastReadDate = &dateCopy
			}
			stats = append(stats, stat)
		}
	}

	sort.Slice(stats, func(i, j int) bool {
		if stats[i].BookName != stats[j].BookName {
			return stats[i].BookName < stats[j].BookName
		}
		if stats[i].ReadCount != stats[j].ReadCount {
			return stats[i].ReadCount > stats[j].ReadCount
		}
		return stats[i].ParticipantName < stats[j].ParticipantName
	})

	return stats, nil
}

func (m *MockDB) GetParticipantStats(ctx context.Context, startDate, endDate time.Time, bookName, participantName string) ([]models.ParticipantBookStat, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	type key struct{ participant, book string }
	counts := make(map[key]int)

	for _, event := range m.events {
		if !startDate.IsZero() && event.Date.Before(startDate) {
			continue
		}
		if !endDate.IsZero() && event.Date.After(endDate) {
			continue
		}
		k := key{event.ParticipantName, event.BookName}
		counts[k]++
	}

	var stats []models.ParticipantBookStat
	for _, p := range m.sortedParticipants() {
		if participantName != "" && p.Name != participantName {
			continue
		}
		for _, book := range m.books {
			if !book.IsReadable {
				continue
			}
			if bookName != "" && book.Name != bookName {
				continue
			}
			k := key{p.Name, book.Name}
			stats = append(stats, models.ParticipantBookStat{
				ParticipantName: p.Name,
				BookName:        book.Name,
				ReadCount:       counts[k],
			})
		}
	}

	sort.Slice(stats, func(i, j int) bool {
		if stats[i].ParticipantName != stats[j].ParticipantName {
			return stats[i].ParticipantName < stats[j].ParticipantName
		}
		if stats[i].ReadCount != stats[j].ReadCount {
			return stats[i].ReadCount > stats[j].ReadCount
		}
		return stats[i].BookName < stats[j].BookName
	})

	return stats, nil
}

// Close does nothing for mock DB
func (m *MockDB) Close() error {
	return nil
}
