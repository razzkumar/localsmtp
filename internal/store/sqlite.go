package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const (
	BoxInbox = "inbox"
	BoxSent  = "sent"
	BoxAll   = "all"
)

const snippetLength = 200

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

const searchClause = ` AND (m.subject LIKE ? ESCAPE '\'
    OR m.from_email LIKE ? ESCAPE '\'
    OR m.from_name LIKE ? ESCAPE '\'
    OR m.plain LIKE ? ESCAPE '\'
    OR EXISTS (SELECT 1 FROM recipients r2 WHERE r2.message_id = m.id
        AND r2.email LIKE ? ESCAPE '\' AND (r2.type <> 'bcc' OR ?)))`

type Store struct {
	db          uncancellableDB
	maxMessages int
}

type uncancellableDB struct {
	*sql.DB
}

func (d uncancellableDB) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return d.DB.ExecContext(context.WithoutCancel(ctx), query, args...)
}

func (d uncancellableDB) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return d.DB.QueryContext(context.WithoutCancel(ctx), query, args...)
}

func (d uncancellableDB) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return d.DB.QueryRowContext(context.WithoutCancel(ctx), query, args...)
}

func (d uncancellableDB) PingContext(ctx context.Context) error {
	return d.DB.PingContext(context.WithoutCancel(ctx))
}

func Open(ctx context.Context, path string, maxMessages int) (*Store, error) {
	trimmed := strings.TrimSpace(path)
	inMemory := false
	if trimmed == "" {
		trimmed = ":memory:"
		inMemory = true
	}
	if strings.Contains(trimmed, "mode=memory") || trimmed == ":memory:" || trimmed == "file::memory:" {
		inMemory = true
	}
	separator := "?"
	if strings.Contains(trimmed, "?") {
		separator = "&"
	}
	db, err := sql.Open("sqlite", trimmed+separator+"_pragma=foreign_keys(1)")
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if !inMemory {
		if _, err := db.ExecContext(ctx, "PRAGMA journal_mode = WAL;"); err != nil {
			return nil, fmt.Errorf("enable WAL: %w", err)
		}
	}
	return &Store{db: uncancellableDB{db}, maxMessages: maxMessages}, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

var migrations = []string{
	`
	CREATE TABLE IF NOT EXISTS users (
		email TEXT PRIMARY KEY,
		created_at INTEGER NOT NULL,
		last_login INTEGER NOT NULL
	);
	CREATE TABLE IF NOT EXISTS messages (
		id TEXT PRIMARY KEY,
		from_email TEXT NOT NULL,
		subject TEXT NOT NULL,
		text_body TEXT,
		html_body TEXT,
		raw BLOB NOT NULL,
		raw_size INTEGER NOT NULL,
		created_at INTEGER NOT NULL
	);
	CREATE TABLE IF NOT EXISTS recipients (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		message_id TEXT NOT NULL,
		email TEXT NOT NULL,
		type TEXT NOT NULL,
		FOREIGN KEY(message_id) REFERENCES messages(id) ON DELETE CASCADE
	);
	CREATE TABLE IF NOT EXISTS attachments (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		message_id TEXT NOT NULL,
		filename TEXT NOT NULL,
		content_type TEXT NOT NULL,
		data BLOB NOT NULL,
		size INTEGER NOT NULL,
		FOREIGN KEY(message_id) REFERENCES messages(id) ON DELETE CASCADE
	);
	CREATE TABLE IF NOT EXISTS message_reads (
		message_id TEXT NOT NULL,
		email TEXT NOT NULL,
		read_at INTEGER NOT NULL,
		PRIMARY KEY (message_id, email),
		FOREIGN KEY(message_id) REFERENCES messages(id) ON DELETE CASCADE
	);
	CREATE INDEX IF NOT EXISTS idx_recipients_email ON recipients(email);
	CREATE INDEX IF NOT EXISTS idx_recipients_email_message ON recipients(email, message_id);
	CREATE INDEX IF NOT EXISTS idx_recipients_message ON recipients(message_id);
	CREATE INDEX IF NOT EXISTS idx_messages_from ON messages(from_email);
	CREATE INDEX IF NOT EXISTS idx_messages_from_created ON messages(from_email, created_at);
	CREATE INDEX IF NOT EXISTS idx_messages_created ON messages(created_at);
	CREATE INDEX IF NOT EXISTS idx_messages_created_id ON messages(created_at, id);
	CREATE INDEX IF NOT EXISTS idx_message_reads_email ON message_reads(email);
	`,
	`
	ALTER TABLE messages ADD COLUMN from_name TEXT NOT NULL DEFAULT '';
	ALTER TABLE messages ADD COLUMN envelope_from TEXT NOT NULL DEFAULT '';
	ALTER TABLE messages ADD COLUMN plain TEXT NOT NULL DEFAULT '';
	ALTER TABLE messages ADD COLUMN in_sent INTEGER NOT NULL DEFAULT 1;
	ALTER TABLE recipients ADD COLUMN in_inbox INTEGER NOT NULL DEFAULT 1;
	ALTER TABLE attachments ADD COLUMN content_id TEXT NOT NULL DEFAULT '';
	UPDATE messages SET plain = trim(replace(replace(coalesce(text_body, ''), char(13), ''), char(10), ' '));
	`,
}

func (s *Store) EnsureSchema(ctx context.Context) error {
	var version int
	if err := s.db.QueryRowContext(ctx, "PRAGMA user_version;").Scan(&version); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	for ; version < len(migrations); version++ {
		if err := s.migrate(ctx, migrations[version], version+1); err != nil {
			return fmt.Errorf("apply schema version %d: %w", version+1, err)
		}
	}
	return nil
}

func (s *Store) migrate(ctx context.Context, statements string, version int) error {
	ctx = context.WithoutCancel(ctx)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, statements); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d;", version)); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Ping(ctx context.Context) error {
	return s.db.PingContext(ctx)
}

func (s *Store) UpsertUser(ctx context.Context, email string, now time.Time) error {
	query := `INSERT INTO users (email, created_at, last_login)
        VALUES (?, ?, ?)
        ON CONFLICT(email) DO UPDATE SET last_login = excluded.last_login;`
	_, err := s.db.ExecContext(ctx, query, email, now.Unix(), now.Unix())
	if err != nil {
		return fmt.Errorf("upsert user: %w", err)
	}
	return nil
}

func (s *Store) InsertMessage(ctx context.Context, message Message, recipients []Recipient, attachments []Attachment) error {
	ctx = context.WithoutCancel(ctx)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	_, err = tx.ExecContext(ctx, `INSERT INTO messages
        (id, from_email, from_name, envelope_from, subject, plain, text_body, html_body, raw, raw_size, created_at)
        VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);`,
		message.ID,
		message.From,
		message.FromName,
		message.EnvelopeFrom,
		message.Subject,
		message.Plain,
		message.TextBody,
		message.HTMLBody,
		message.Raw,
		message.RawSize,
		message.CreatedAt.Unix(),
	)
	if err != nil {
		return fmt.Errorf("insert message: %w", err)
	}

	for _, recipient := range recipients {
		_, err = tx.ExecContext(ctx, `INSERT INTO recipients (message_id, email, type, in_inbox)
            VALUES (?, ?, ?, ?);`, message.ID, recipient.Email, recipient.Type, recipient.InInbox)
		if err != nil {
			return fmt.Errorf("insert recipient: %w", err)
		}
	}

	for _, attachment := range attachments {
		_, err = tx.ExecContext(ctx, `INSERT INTO attachments
            (message_id, filename, content_type, content_id, data, size)
            VALUES (?, ?, ?, ?, ?, ?);`,
			message.ID,
			attachment.Filename,
			attachment.ContentType,
			attachment.ContentID,
			attachment.Data,
			attachment.Size,
		)
		if err != nil {
			return fmt.Errorf("insert attachment: %w", err)
		}
	}

	if s.maxMessages > 0 {
		_, err = tx.ExecContext(ctx, `DELETE FROM messages WHERE rowid IN (
            SELECT rowid FROM messages ORDER BY created_at DESC, rowid DESC LIMIT -1 OFFSET ?);`, s.maxMessages)
		if err != nil {
			return fmt.Errorf("prune messages: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit message: %w", err)
	}
	return nil
}

func (s *Store) MarkRead(ctx context.Context, email string, ids []string, now time.Time) error {
	idList, err := json.Marshal(ids)
	if err != nil {
		return fmt.Errorf("mark read: %w", err)
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO message_reads (message_id, email, read_at)
        SELECT id, ?, ? FROM messages WHERE id IN (SELECT value FROM json_each(?))
        ON CONFLICT(message_id, email) DO NOTHING;`,
		email, now.Unix(), string(idList))
	if err != nil {
		return fmt.Errorf("mark read: %w", err)
	}
	return nil
}

func (s *Store) MarkUnread(ctx context.Context, email string, ids []string) error {
	idList, err := json.Marshal(ids)
	if err != nil {
		return fmt.Errorf("mark unread: %w", err)
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM message_reads
        WHERE email = ? AND message_id IN (SELECT value FROM json_each(?));`, email, string(idList))
	if err != nil {
		return fmt.Errorf("mark unread: %w", err)
	}
	return nil
}

func (s *Store) UnreadCounts(ctx context.Context, emails []string) (map[string]int32, error) {
	counts := make(map[string]int32, len(emails))
	for _, email := range emails {
		var total int64
		err := s.db.QueryRowContext(ctx, `SELECT COUNT(1)
            FROM messages m
            WHERE EXISTS (SELECT 1 FROM recipients r WHERE r.message_id = m.id AND r.email = ? AND r.in_inbox = 1)
              AND NOT EXISTS (SELECT 1 FROM message_reads mr WHERE mr.message_id = m.id AND mr.email = ?);`,
			email, email).Scan(&total)
		if err != nil {
			return nil, fmt.Errorf("count unread: %w", err)
		}
		if total < 0 {
			total = 0
		}
		if total > int64(^uint32(0)>>1) {
			total = int64(^uint32(0) >> 1)
		}
		counts[email] = int32(total)
	}
	return counts, nil
}

func (s *Store) ListMessages(ctx context.Context, email, box, search, sort string, offset, limit int32) ([]MessageSummary, int32, error) {
	if limit <= 0 {
		limit = 10
	}
	if offset < 0 {
		offset = 0
	}

	baseQuery := " FROM messages m"
	whereQuery := ""
	args := []any{}

	switch box {
	case BoxAll:
		whereQuery = " WHERE 1 = 1"
	case BoxSent:
		whereQuery = " WHERE m.from_email = ? AND m.in_sent = 1"
		args = append(args, email)
	default:
		whereQuery = " WHERE EXISTS (SELECT 1 FROM recipients r WHERE r.message_id = m.id AND r.email = ? AND r.in_inbox = 1)"
		args = append(args, email)
	}

	search = strings.TrimSpace(search)
	if search != "" {
		term := "%" + likeEscaper.Replace(search) + "%"
		bccSearchable := box != BoxInbox
		whereQuery += searchClause
		args = append(args, term, term, term, term, term, bccSearchable)
	}

	countQuery := "SELECT COUNT(1)" + baseQuery + whereQuery
	var totalCount int64
	if err := s.db.QueryRowContext(ctx, countQuery, args...).Scan(&totalCount); err != nil {
		return nil, 0, fmt.Errorf("count messages: %w", err)
	}
	if totalCount < 0 {
		totalCount = 0
	}
	if totalCount > int64(^uint32(0)>>1) {
		totalCount = int64(^uint32(0) >> 1)
	}

	orderBy := " ORDER BY m.created_at DESC, m.rowid DESC"
	switch sort {
	case "oldest", "asc":
		orderBy = " ORDER BY m.created_at ASC, m.rowid ASC"
	}

	listQuery := `SELECT m.id, m.from_email, m.from_name, m.subject, substr(m.plain, 1, ?), m.created_at,
		EXISTS(SELECT 1 FROM message_reads mr WHERE mr.message_id = m.id AND mr.email = ?),
		EXISTS(SELECT 1 FROM attachments a WHERE a.message_id = m.id AND a.content_id = '')` + baseQuery + whereQuery + orderBy + " LIMIT ? OFFSET ?"
	listArgs := append([]any{snippetLength, email}, args...)
	listArgs = append(listArgs, limit, offset)

	rows, err := s.db.QueryContext(ctx, listQuery, listArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("list messages: %w", err)
	}
	defer rows.Close()

	var messages []MessageSummary
	var ids []string
	for rows.Next() {
		var summary MessageSummary
		var createdAt int64
		if err := rows.Scan(
			&summary.ID,
			&summary.From,
			&summary.FromName,
			&summary.Subject,
			&summary.Snippet,
			&createdAt,
			&summary.Read,
			&summary.HasAttachments,
		); err != nil {
			return nil, 0, fmt.Errorf("scan message: %w", err)
		}
		summary.CreatedAt = time.Unix(createdAt, 0)
		messages = append(messages, summary)
		ids = append(ids, summary.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("list messages: %w", err)
	}

	if len(ids) == 0 {
		return messages, int32(totalCount), nil
	}

	recipients, err := s.listRecipients(ctx, ids)
	if err != nil {
		return nil, 0, err
	}
	for i := range messages {
		messages[i].RecipientGroups = recipients[messages[i].ID]
	}
	return messages, int32(totalCount), nil
}

func (s *Store) GetMessage(ctx context.Context, id string) (Message, []Recipient, []Attachment, error) {
	var message Message
	var createdAt int64
	row := s.db.QueryRowContext(ctx, `SELECT id, from_email, from_name, envelope_from, subject, text_body, html_body, raw, raw_size, created_at
        FROM messages WHERE id = ?;`, id)
	if err := row.Scan(
		&message.ID,
		&message.From,
		&message.FromName,
		&message.EnvelopeFrom,
		&message.Subject,
		&message.TextBody,
		&message.HTMLBody,
		&message.Raw,
		&message.RawSize,
		&createdAt,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Message{}, nil, nil, sql.ErrNoRows
		}
		return Message{}, nil, nil, fmt.Errorf("get message: %w", err)
	}
	message.CreatedAt = time.Unix(createdAt, 0)

	recipients, err := s.getRecipients(ctx, id)
	if err != nil {
		return Message{}, nil, nil, err
	}
	attachments, err := s.getAttachments(ctx, id)
	if err != nil {
		return Message{}, nil, nil, err
	}
	return message, recipients, attachments, nil
}

func (s *Store) DeleteMessages(ctx context.Context, email, box string, ids []string) (int64, error) {
	idList, err := json.Marshal(ids)
	if err != nil {
		return 0, fmt.Errorf("delete messages: %w", err)
	}
	query := `UPDATE recipients SET in_inbox = 0
        WHERE email = ? AND in_inbox = 1 AND message_id IN (SELECT value FROM json_each(?));`
	args := []any{email, string(idList)}
	switch box {
	case BoxAll:
		query = `DELETE FROM messages WHERE id IN (SELECT value FROM json_each(?));`
		args = []any{string(idList)}
	case BoxSent:
		query = `UPDATE messages SET in_sent = 0
            WHERE from_email = ? AND in_sent = 1 AND id IN (SELECT value FROM json_each(?));`
	}
	result, err := s.db.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, fmt.Errorf("delete messages: %w", err)
	}
	deleted, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("delete messages: %w", err)
	}
	return deleted, nil
}

func (s *Store) GetAttachment(ctx context.Context, messageID string, attachmentID int64) (Attachment, error) {
	var attachment Attachment
	err := s.db.QueryRowContext(ctx, `SELECT id, message_id, filename, content_type, data, size
        FROM attachments WHERE id = ? AND message_id = ?;`, attachmentID, messageID).Scan(
		&attachment.ID,
		&attachment.MessageID,
		&attachment.Filename,
		&attachment.ContentType,
		&attachment.Data,
		&attachment.Size,
	)
	if err != nil {
		return Attachment{}, fmt.Errorf("get attachment: %w", err)
	}
	return attachment, nil
}

func (s *Store) getRecipients(ctx context.Context, messageID string) ([]Recipient, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT email, type FROM recipients WHERE message_id = ? ORDER BY id;`, messageID)
	if err != nil {
		return nil, fmt.Errorf("get recipients: %w", err)
	}
	defer rows.Close()

	var recipients []Recipient
	for rows.Next() {
		var recipient Recipient
		if err := rows.Scan(&recipient.Email, &recipient.Type); err != nil {
			return nil, fmt.Errorf("get recipients: %w", err)
		}
		recipients = append(recipients, recipient)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("get recipients: %w", err)
	}
	return recipients, nil
}

func (s *Store) getAttachments(ctx context.Context, messageID string) ([]Attachment, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, message_id, filename, content_type, content_id, size FROM attachments WHERE message_id = ? ORDER BY id;`, messageID)
	if err != nil {
		return nil, fmt.Errorf("get attachments: %w", err)
	}
	defer rows.Close()

	var attachments []Attachment
	for rows.Next() {
		var attachment Attachment
		if err := rows.Scan(&attachment.ID, &attachment.MessageID, &attachment.Filename, &attachment.ContentType, &attachment.ContentID, &attachment.Size); err != nil {
			return nil, fmt.Errorf("get attachments: %w", err)
		}
		attachments = append(attachments, attachment)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("get attachments: %w", err)
	}
	return attachments, nil
}

func (s *Store) listRecipients(ctx context.Context, messageIDs []string) (map[string]map[string][]string, error) {
	if len(messageIDs) == 0 {
		return map[string]map[string][]string{}, nil
	}
	placeholders := strings.Repeat("?,", len(messageIDs))
	placeholders = strings.TrimSuffix(placeholders, ",")
	query := fmt.Sprintf(`SELECT message_id, email, type FROM recipients WHERE message_id IN (%s) ORDER BY id;`, placeholders)

	args := make([]any, len(messageIDs))
	for i, id := range messageIDs {
		args[i] = id
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list recipients: %w", err)
	}
	defer rows.Close()

	result := make(map[string]map[string][]string)
	for rows.Next() {
		var messageID string
		var email string
		var rtype string
		if err := rows.Scan(&messageID, &email, &rtype); err != nil {
			return nil, fmt.Errorf("list recipients: %w", err)
		}
		if _, ok := result[messageID]; !ok {
			result[messageID] = map[string][]string{}
		}
		result[messageID][rtype] = append(result[messageID][rtype], email)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list recipients: %w", err)
	}
	return result, nil
}
