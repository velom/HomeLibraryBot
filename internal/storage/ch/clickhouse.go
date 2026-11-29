package ch

import (
	"context"
	"crypto/tls"
	"fmt"
	"strings"
	"sync"
	"time"

	"library/internal/models"
	"library/internal/storage"

	"github.com/ClickHouse/clickhouse-go/v2"
)

type ClickHouseDB struct {
	conn clickhouse.Conn
	// Serialize writes through this instance while a rename moves both book and history.
	writeMu sync.Mutex
}

// NewClickHouseDB creates a new ClickHouse database connection
func NewClickHouseDB(host string, port int, database, user, password string, useTLS bool) (*ClickHouseDB, error) {
	addr := fmt.Sprintf("%s:%d", host, port)

	options := &clickhouse.Options{
		Addr:     []string{addr},
		Protocol: clickhouse.Native,
		Auth: clickhouse.Auth{
			Database: database,
			Username: user,
			Password: password,
		},
	}

	// Configure TLS if enabled
	if useTLS {
		options.TLS = &tls.Config{
			InsecureSkipVerify: false,
		}
	}

	conn, err := clickhouse.Open(options)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to ClickHouse: %w", err)
	}

	// Test the connection
	if err := conn.Ping(context.Background()); err != nil {
		return nil, fmt.Errorf("failed to ping ClickHouse: %w", err)
	}

	return &ClickHouseDB{conn: conn}, nil
}

// Initialize is a no-op - tables are managed via migrations
func (db *ClickHouseDB) Initialize(ctx context.Context) error {
	// Tables are managed via migrations (see migrations/ directory)
	// This method is kept for interface compatibility
	return nil
}

// CreateBook creates a new book and returns the book name as identifier
func (db *ClickHouseDB) CreateBook(ctx context.Context, name string) (string, error) {
	db.writeMu.Lock()
	defer db.writeMu.Unlock()

	err := db.conn.Exec(ctx, `INSERT INTO books (name, is_readable) VALUES (?, ?)`,
		name, true)
	if err != nil {
		return "", fmt.Errorf("failed to create book: %w", err)
	}
	return name, nil
}

// ListReadableBooks returns all books that are available to read
func (db *ClickHouseDB) ListReadableBooks(ctx context.Context) ([]models.Book, error) {
	rows, err := db.conn.Query(ctx, `SELECT name, is_readable, labels FROM books WHERE is_readable = true ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("failed to list readable books: %w", err)
	}
	defer rows.Close()

	var books []models.Book
	for rows.Next() {
		var book models.Book
		if err := rows.Scan(&book.Name, &book.IsReadable, &book.Labels); err != nil {
			return nil, fmt.Errorf("failed to scan book: %w", err)
		}
		books = append(books, book)
	}
	return books, nil
}

// AddLabelToBook adds a label to a book's labels array
func (db *ClickHouseDB) AddLabelToBook(ctx context.Context, bookName string, label string) error {
	db.writeMu.Lock()
	defer db.writeMu.Unlock()

	if err := storage.ValidateLabel(label); err != nil {
		return err
	}
	if err := db.requireBook(ctx, bookName); err != nil {
		return err
	}

	// Use lightweight UPDATE (available in ClickHouse 25+)
	err := db.conn.Exec(ctx, `
		UPDATE books
		SET labels = arrayDistinct(arrayConcat(labels, [?]))
		WHERE name = ?`,
		label, bookName)
	if err != nil {
		return fmt.Errorf("failed to add label to book: %w", err)
	}
	return nil
}

// GetBooksWithoutLabel returns books that don't have the specified label
func (db *ClickHouseDB) GetBooksWithoutLabel(ctx context.Context, label string) ([]models.Book, error) {
	rows, err := db.conn.Query(ctx, `
		SELECT name, is_readable, labels
		FROM books
		WHERE is_readable = true AND NOT has(labels, ?)
		ORDER BY name`,
		label)
	if err != nil {
		return nil, fmt.Errorf("failed to get books without label: %w", err)
	}
	defer rows.Close()

	var books []models.Book
	for rows.Next() {
		var book models.Book
		if err := rows.Scan(&book.Name, &book.IsReadable, &book.Labels); err != nil {
			return nil, fmt.Errorf("failed to scan book: %w", err)
		}
		books = append(books, book)
	}
	return books, nil
}

// GetBooksByLabel returns books that have the specified label
func (db *ClickHouseDB) GetBooksByLabel(ctx context.Context, label string) ([]models.Book, error) {
	rows, err := db.conn.Query(ctx, `
		SELECT name, is_readable, labels
		FROM books
		WHERE is_readable = true AND has(labels, ?)
		ORDER BY name`,
		label)
	if err != nil {
		return nil, fmt.Errorf("failed to get books by label: %w", err)
	}
	defer rows.Close()

	var books []models.Book
	for rows.Next() {
		var book models.Book
		if err := rows.Scan(&book.Name, &book.IsReadable, &book.Labels); err != nil {
			return nil, fmt.Errorf("failed to scan book: %w", err)
		}
		books = append(books, book)
	}
	return books, nil
}

// GetAllLabels returns all unique labels across all books
func (db *ClickHouseDB) GetAllLabels(ctx context.Context) ([]string, error) {
	rows, err := db.conn.Query(ctx, `
		SELECT DISTINCT arrayJoin(labels) as label
		FROM books
		WHERE length(labels) > 0
		ORDER BY label`)
	if err != nil {
		return nil, fmt.Errorf("failed to get all labels: %w", err)
	}
	defer rows.Close()

	var labels []string
	for rows.Next() {
		var label string
		if err := rows.Scan(&label); err != nil {
			return nil, fmt.Errorf("failed to scan label: %w", err)
		}
		labels = append(labels, label)
	}
	return labels, nil
}

// ListParticipants returns all participants
func (db *ClickHouseDB) ListParticipants(ctx context.Context) ([]models.Participant, error) {
	rows, err := db.conn.Query(ctx, `SELECT name, is_parent FROM participants ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("failed to list participants: %w", err)
	}
	defer rows.Close()

	var participants []models.Participant
	for rows.Next() {
		var participant models.Participant
		if err := rows.Scan(&participant.Name, &participant.IsParent); err != nil {
			return nil, fmt.Errorf("failed to scan participant: %w", err)
		}
		participants = append(participants, participant)
	}
	return participants, nil
}

// CreateEvent creates a new reading event
func (db *ClickHouseDB) CreateEvent(ctx context.Context, date time.Time, bookName, participantName string) error {
	db.writeMu.Lock()
	defer db.writeMu.Unlock()

	if err := db.requireBook(ctx, bookName); err != nil {
		return err
	}

	err := db.conn.Exec(ctx, `INSERT INTO events (date, book_name, participant_name) VALUES (?, ?, ?)`,
		date, bookName, participantName)
	if err != nil {
		return fmt.Errorf("failed to create event: %w", err)
	}
	return nil
}

// GetLastEvents returns the last N events
func (db *ClickHouseDB) GetLastEvents(ctx context.Context, limit int) ([]models.Event, error) {
	rows, err := db.conn.Query(ctx, `SELECT date, book_name, participant_name FROM events ORDER BY date DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to get last events: %w", err)
	}
	defer rows.Close()

	var events []models.Event
	for rows.Next() {
		var event models.Event
		if err := rows.Scan(&event.Date, &event.BookName, &event.ParticipantName); err != nil {
			return nil, fmt.Errorf("failed to scan event: %w", err)
		}
		events = append(events, event)
	}
	return events, nil
}

func (db *ClickHouseDB) GetLastEventsFiltered(ctx context.Context, limit int, since, until time.Time, participant string) ([]models.Event, error) {
	query := `SELECT date, book_name, participant_name FROM events WHERE 1=1`
	var args []interface{}

	if !since.IsZero() {
		query += ` AND date >= ?`
		args = append(args, since)
	}
	if !until.IsZero() {
		query += ` AND date <= ?`
		args = append(args, until)
	}
	if participant != "" {
		query += ` AND lower(participant_name) = lower(?)`
		args = append(args, participant)
	}

	query += ` ORDER BY date DESC LIMIT ?`
	args = append(args, limit)

	rows, err := db.conn.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to get filtered events: %w", err)
	}
	defer rows.Close()

	var events []models.Event
	for rows.Next() {
		var event models.Event
		if err := rows.Scan(&event.Date, &event.BookName, &event.ParticipantName); err != nil {
			return nil, fmt.Errorf("failed to scan event: %w", err)
		}
		events = append(events, event)
	}
	return events, nil
}

// GetTopBooks returns top N books by read count within the specified time period
// If participantName is empty, returns statistics for all children (IsParent=false)
// If participantName is provided, returns statistics only for that participant
func (db *ClickHouseDB) GetTopBooks(ctx context.Context, limit int, startDate, endDate time.Time, participantName string) ([]models.BookStat, error) {
	var query string
	var args []interface{}

	if participantName == "" {
		// Get stats for all children
		query = `
			SELECT
				e.book_name,
				toInt32(COUNT(*)) as read_count
			FROM events e
			INNER JOIN participants p ON e.participant_name = p.name
			WHERE e.date >= ?
				AND e.date <= ?
				AND p.is_parent = false
			GROUP BY e.book_name
			ORDER BY read_count DESC, e.book_name ASC
		`
		args = []interface{}{startDate, endDate}
		if limit > 0 {
			query += " LIMIT ?"
			args = append(args, limit)
		}
	} else {
		// Get stats for specific participant
		query = `
			SELECT
				book_name,
				toInt32(COUNT(*)) as read_count
			FROM events
			WHERE date >= ?
				AND date <= ?
				AND participant_name = ?
			GROUP BY book_name
			ORDER BY read_count DESC, book_name ASC
		`
		args = []interface{}{startDate, endDate, participantName}
		if limit > 0 {
			query += " LIMIT ?"
			args = append(args, limit)
		}
	}

	rows, err := db.conn.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to get top books: %w", err)
	}
	defer rows.Close()

	var stats []models.BookStat
	for rows.Next() {
		var bookName string
		var readCount int32
		if err := rows.Scan(&bookName, &readCount); err != nil {
			return nil, fmt.Errorf("failed to scan book stat: %w", err)
		}
		stats = append(stats, models.BookStat{
			BookName:  bookName,
			ReadCount: int(readCount),
		})
	}
	return stats, nil
}

// GetRarelyReadBooks returns books ordered by how long ago they were last read
// If childrenOnly is true, only considers reads by children (IsParent=false)
// If childrenOnly is false, considers reads by all participants
// If label is not empty, only returns books with that label
// Books never read are included with DaysSinceLastRead=-1
func (db *ClickHouseDB) GetRarelyReadBooks(ctx context.Context, limit int, childrenOnly bool, label string, excludeLabels []string) ([]models.RareBookStat, error) {
	var query string
	var args []interface{}

	// Build dynamic WHERE conditions
	excludeCondition := ""
	if len(excludeLabels) > 0 {
		excludeCondition = " AND NOT hasAny(b.labels, ?)"
	}

	if childrenOnly {
		// Only consider reads by children
		if label != "" {
			query = `
				SELECT
					b.name as book_name,
					max(e.date) as last_read_date,
					if(max(e.date) <= toDateTime(0), -1, dateDiff('day', max(e.date), now())) as days_since_last_read
				FROM books b
				LEFT JOIN (
					SELECT e.book_name, e.date
					FROM events e
					INNER JOIN participants p ON e.participant_name = p.name
					WHERE p.is_parent = false
				) e ON b.name = e.book_name
				WHERE b.is_readable = true AND has(b.labels, ?)` + excludeCondition + `
				GROUP BY b.name
				ORDER BY
					(max(e.date) <= toDateTime(0)) ASC,
					days_since_last_read DESC,
					book_name ASC
				LIMIT ?
			`
			args = []interface{}{label}
			if len(excludeLabels) > 0 {
				args = append(args, excludeLabels)
			}
			args = append(args, limit)
		} else {
			query = `
				SELECT
					b.name as book_name,
					max(e.date) as last_read_date,
					if(max(e.date) <= toDateTime(0), -1, dateDiff('day', max(e.date), now())) as days_since_last_read
				FROM books b
				LEFT JOIN (
					SELECT e.book_name, e.date
					FROM events e
					INNER JOIN participants p ON e.participant_name = p.name
					WHERE p.is_parent = false
				) e ON b.name = e.book_name
				WHERE b.is_readable = true` + excludeCondition + `
				GROUP BY b.name
				ORDER BY
					(max(e.date) <= toDateTime(0)) ASC,
					days_since_last_read DESC,
					book_name ASC
				LIMIT ?
			`
			args = []interface{}{}
			if len(excludeLabels) > 0 {
				args = append(args, excludeLabels)
			}
			args = append(args, limit)
		}
	} else {
		// Consider reads by all participants
		if label != "" {
			query = `
				SELECT
					b.name as book_name,
					max(e.date) as last_read_date,
					if(max(e.date) <= toDateTime(0), -1, dateDiff('day', max(e.date), now())) as days_since_last_read
				FROM books b
				LEFT JOIN events e ON b.name = e.book_name
				WHERE b.is_readable = true AND has(b.labels, ?)` + excludeCondition + `
				GROUP BY b.name
				ORDER BY
					(max(e.date) <= toDateTime(0)) ASC,
					days_since_last_read DESC,
					book_name ASC
				LIMIT ?
			`
			args = []interface{}{label}
			if len(excludeLabels) > 0 {
				args = append(args, excludeLabels)
			}
			args = append(args, limit)
		} else {
			query = `
				SELECT
					b.name as book_name,
					max(e.date) as last_read_date,
					if(max(e.date) <= toDateTime(0), -1, dateDiff('day', max(e.date), now())) as days_since_last_read
				FROM books b
				LEFT JOIN events e ON b.name = e.book_name
				WHERE b.is_readable = true` + excludeCondition + `
				GROUP BY b.name
				ORDER BY
					(max(e.date) <= toDateTime(0)) ASC,
					days_since_last_read DESC,
					book_name ASC
				LIMIT ?
			`
			args = []interface{}{}
			if len(excludeLabels) > 0 {
				args = append(args, excludeLabels)
			}
			args = append(args, limit)
		}
	}

	rows, err := db.conn.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to get rarely read books: %w", err)
	}
	defer rows.Close()

	var stats []models.RareBookStat
	epoch := time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC)

	for rows.Next() {
		var bookName string
		var lastReadDate time.Time
		var daysSinceLastRead int64

		if err := rows.Scan(&bookName, &lastReadDate, &daysSinceLastRead); err != nil {
			return nil, fmt.Errorf("failed to scan rare book stat: %w", err)
		}

		// ClickHouse returns epoch (1970-01-01) for NULL DateTime values
		// Convert epoch to nil pointer
		var lastReadPtr *time.Time
		if lastReadDate.After(epoch) {
			lastReadPtr = &lastReadDate
		}

		stats = append(stats, models.RareBookStat{
			BookName:          bookName,
			LastReadDate:      lastReadPtr,
			DaysSinceLastRead: int(daysSinceLastRead),
		})
	}

	return stats, nil
}

func (db *ClickHouseDB) GetDetailedBookStats(ctx context.Context, startDate, endDate time.Time, bookName, participantName string) ([]models.DetailedBookStat, error) {
	var conditions []string
	var joinConditions []string
	var args []interface{}

	conditions = append(conditions, "b.is_readable = true")

	// Date filters go into JOIN condition to preserve zero counts in LEFT JOIN
	if !startDate.IsZero() {
		joinConditions = append(joinConditions, "e.date >= ?")
		args = append(args, startDate)
	}
	if !endDate.IsZero() {
		joinConditions = append(joinConditions, "e.date <= ?")
		args = append(args, endDate)
	}
	// Entity filters go into WHERE
	if bookName != "" {
		conditions = append(conditions, "b.name = ?")
		args = append(args, bookName)
	}
	if participantName != "" {
		conditions = append(conditions, "p.name = ?")
		args = append(args, participantName)
	}

	joinOn := "b.name = e.book_name AND p.name = e.participant_name"
	if len(joinConditions) > 0 {
		joinOn += " AND " + strings.Join(joinConditions, " AND ")
	}

	query := fmt.Sprintf(`
		SELECT
			b.name AS book_name,
			p.name AS participant_name,
			-- LEFT JOIN fills unmatched rows with defaults (not NULL), so count(e.col) would be 1
			toInt32(countIf(e.book_name != '')) AS read_count,
			max(e.date) AS last_read_date
		FROM books b
		CROSS JOIN participants p
		LEFT JOIN events e ON %s
		WHERE %s
		GROUP BY b.name, p.name
		ORDER BY b.name ASC, read_count DESC, p.name ASC
	`, joinOn, strings.Join(conditions, " AND "))

	rows, err := db.conn.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to get detailed book stats: %w", err)
	}
	defer rows.Close()

	epoch := time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC)
	var stats []models.DetailedBookStat
	for rows.Next() {
		var bName, pName string
		var readCount int32
		var lastReadDate time.Time
		if err := rows.Scan(&bName, &pName, &readCount, &lastReadDate); err != nil {
			return nil, fmt.Errorf("failed to scan detailed book stat: %w", err)
		}
		var lastReadPtr *time.Time
		if lastReadDate.After(epoch) {
			lastReadPtr = &lastReadDate
		}
		stats = append(stats, models.DetailedBookStat{
			BookName:        bName,
			ParticipantName: pName,
			ReadCount:       int(readCount),
			LastReadDate:    lastReadPtr,
		})
	}
	return stats, nil
}

func (db *ClickHouseDB) GetParticipantStats(ctx context.Context, startDate, endDate time.Time, bookName, participantName string) ([]models.ParticipantBookStat, error) {
	var conditions []string
	var joinConditions []string
	var args []interface{}

	conditions = append(conditions, "b.is_readable = true")

	if !startDate.IsZero() {
		joinConditions = append(joinConditions, "e.date >= ?")
		args = append(args, startDate)
	}
	if !endDate.IsZero() {
		joinConditions = append(joinConditions, "e.date <= ?")
		args = append(args, endDate)
	}
	if bookName != "" {
		conditions = append(conditions, "b.name = ?")
		args = append(args, bookName)
	}
	if participantName != "" {
		conditions = append(conditions, "p.name = ?")
		args = append(args, participantName)
	}

	joinOn := "p.name = e.participant_name AND b.name = e.book_name"
	if len(joinConditions) > 0 {
		joinOn += " AND " + strings.Join(joinConditions, " AND ")
	}

	query := fmt.Sprintf(`
		SELECT
			p.name AS participant_name,
			b.name AS book_name,
			-- LEFT JOIN fills unmatched rows with defaults (not NULL), so count(e.col) would be 1
			toInt32(countIf(e.book_name != '')) AS read_count
		FROM participants p
		CROSS JOIN books b
		LEFT JOIN events e ON %s
		WHERE %s
		GROUP BY p.name, b.name
		ORDER BY p.name ASC, read_count DESC, b.name ASC
	`, joinOn, strings.Join(conditions, " AND "))

	rows, err := db.conn.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to get participant stats: %w", err)
	}
	defer rows.Close()

	var stats []models.ParticipantBookStat
	for rows.Next() {
		var pName, bName string
		var readCount int32
		if err := rows.Scan(&pName, &bName, &readCount); err != nil {
			return nil, fmt.Errorf("failed to scan participant stat: %w", err)
		}
		stats = append(stats, models.ParticipantBookStat{
			ParticipantName: pName,
			BookName:        bName,
			ReadCount:       int(readCount),
		})
	}
	return stats, nil
}

// Close closes the database connection
func (db *ClickHouseDB) Close() error {
	if db.conn != nil {
		return db.conn.Close()
	}
	return nil
}
