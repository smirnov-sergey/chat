package repository

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"chat/internal/model/conversation"
)

const conversationMessagePageSize = 50

const conversationMessagesQuery = `
	SELECT m.id, m.conversation_id, m.sender_user_id, u.username, m.client_message_id::text, m.kind, m.text, m.created_at, m.edited_at, m.original_text_hash,
	       f.id, f.conversation_message_id, f.storage_key::text, f.filename, f.size, f.mime_type, f.file_sha256, f.metadata
	FROM conversations_messages AS m
		JOIN users AS u ON u.id = m.sender_user_id
		LEFT JOIN conversations_messages_files f ON f.conversation_message_id = m.id AND m.kind = $3
	WHERE m.conversation_id = $1`

const visibleConversationMessagesQuery = conversationMessagesQuery + `
	AND m.deleted_at IS NULL
	AND NOT EXISTS (
		SELECT 1 FROM conversations_messages_deletions d
		WHERE d.conversation_message_id = m.id AND d.user_id = $2
	)`

type conversationMessageQueryer interface {
	rowQueryer
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

type ConversationMessageRepository struct {
	db conversationMessageQueryer
}

func NewConversationMessageRepository(db conversationMessageQueryer) *ConversationMessageRepository {
	return &ConversationMessageRepository{db: db}
}

// FindByClientMessageID возвращает nil, если сообщение с таким идентификатором отсутствует.
// Для удалённого сообщения возвращает ErrMessageDeleted.
func (repo *ConversationMessageRepository) FindByClientMessageID(ctx context.Context, conversationID, senderUserID int64, clientMessageID string) (*conversation.Message, error) {
	var message conversation.Message
	var text *string

	row := repo.db.QueryRowContext(ctx, `
		SELECT m.id, m.conversation_id, m.sender_user_id, u.username, m.client_message_id::text, m.kind,
		       CASE WHEN m.deleted_at IS NOT NULL OR EXISTS (
		           SELECT 1 FROM conversations_messages_deletions d
		           WHERE d.conversation_message_id = m.id
		             AND d.user_id = $2
		       ) THEN NULL ELSE m.text END,
		       m.created_at, m.edited_at, m.original_text_hash,
		       f.id, f.conversation_message_id, f.storage_key::text, f.filename, f.size, f.mime_type, f.file_sha256, f.metadata
		FROM conversations_messages m
			JOIN users u ON u.id = m.sender_user_id
			LEFT JOIN conversations_messages_files f ON f.conversation_message_id = m.id AND m.kind = $4
		WHERE m.conversation_id = $1
		  AND m.sender_user_id = $2
		  AND m.client_message_id = $3`,
		conversationID, senderUserID, clientMessageID, conversation.MessageKindSent)
	file, err := scanMessageFile(row,
		&message.ID, &message.ConversationID, &message.SenderUserID, &message.SenderUsername,
		&message.ClientMessageID, &message.Kind, &text, &message.CreatedAt, &message.EditedAt, &message.OriginalTextHash,
	)

	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("find conversation message by client ID: %w", err)
	}

	if text == nil {
		return nil, conversation.ErrMessageDeleted
	}
	message.Text = *text
	message.File = file

	return &message, nil
}

func (repo *ConversationMessageRepository) List(ctx context.Context, conversationID, currentUserID int64, beforeID *int64) (*conversation.MessagePage, error) {
	if beforeID != nil {
		query := visibleConversationMessagesQuery + " AND m.id < $4 ORDER BY m.id DESC LIMIT $5"
		return repo.listPage(ctx, query, conversationID, currentUserID, conversation.MessageKindSent, *beforeID, conversationMessagePageSize+1)
	}

	query := visibleConversationMessagesQuery + " ORDER BY m.id DESC LIMIT $4"
	return repo.listPage(ctx, query, conversationID, currentUserID, conversation.MessageKindSent, conversationMessagePageSize+1)
}

func (repo *ConversationMessageRepository) ListAfter(ctx context.Context, conversationID, currentUserID, afterID int64) (*conversation.MessagePage, error) {
	query := visibleConversationMessagesQuery + " AND m.id > $4 ORDER BY m.id ASC LIMIT $5"
	return repo.listPage(ctx, query, conversationID, currentUserID, conversation.MessageKindSent, afterID, conversationMessagePageSize+1)
}

func (repo *ConversationMessageRepository) Search(ctx context.Context, conversationID, currentUserID int64, text string, beforeID *int64) (*conversation.MessagePage, error) {
	pattern := "%" + strings.NewReplacer(
		`\`, `\\`,
		`%`, `\%`,
		`_`, `\_`,
	).Replace(text) + "%"
	query := visibleConversationMessagesQuery + " AND m.kind = $3 AND m.text ILIKE $4"

	if beforeID != nil {
		query += " AND m.id < $5 ORDER BY m.id DESC LIMIT $6"
		return repo.listPage(ctx, query, conversationID, currentUserID, conversation.MessageKindSent, pattern, *beforeID, conversationMessagePageSize+1)
	}

	query += " ORDER BY m.id DESC LIMIT $5"

	return repo.listPage(ctx, query, conversationID, currentUserID, conversation.MessageKindSent, pattern, conversationMessagePageSize+1)
}

// ListGroupMessageReaders возвращает прочитавших сообщение текущих участников группы.
// Запрос доступен автору обычного сообщения, пока он состоит в группе.
func (repo *ConversationMessageRepository) ListGroupMessageReaders(ctx context.Context, conversationID, currentUserID, messageID int64) ([]conversation.GroupMember, error) {
	rows, err := repo.db.QueryContext(ctx, `
		SELECT u.id, u.username
		FROM conversations_messages m
			JOIN conversations_group g ON g.conversation_id = m.conversation_id
			JOIN conversations_members author ON author.conversation_id = m.conversation_id AND author.user_id = m.sender_user_id
			LEFT JOIN conversations_members reader ON reader.conversation_id = m.conversation_id
				AND reader.user_id <> m.sender_user_id
				AND reader.last_read_message_id >= m.id
			LEFT JOIN users u ON u.id = reader.user_id
		WHERE m.conversation_id = $1
		  AND m.sender_user_id = $2
		  AND m.id = $3
		  AND m.kind = $4
		  AND m.deleted_at IS NULL
		  AND NOT EXISTS (
		      SELECT 1 FROM conversations_messages_deletions d
		      WHERE d.conversation_message_id = m.id
		        AND d.user_id = $2
		  )
		ORDER BY u.username`, conversationID, currentUserID, messageID, conversation.MessageKindSent)
	if err != nil {
		return nil, fmt.Errorf("list group message readers: %w", err)
	}
	defer rows.Close()

	readers := make([]conversation.GroupMember, 0)
	found := false
	for rows.Next() {
		found = true
		var userID sql.NullInt64
		var username sql.NullString
		if err := rows.Scan(&userID, &username); err != nil {
			return nil, fmt.Errorf("scan group message reader: %w", err)
		}

		if userID.Valid {
			readers = append(readers, conversation.GroupMember{UserID: userID.Int64, Username: username.String})
		}
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read group message readers: %w", err)
	}

	if !found {
		return nil, conversation.ErrNotFound
	}

	return readers, nil
}

func (repo *ConversationMessageRepository) listPage(ctx context.Context, query string, args ...any) (*conversation.MessagePage, error) {
	rows, err := repo.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list conversation messages: %w", err)
	}
	defer rows.Close()

	page := &conversation.MessagePage{Messages: make([]conversation.Message, 0, conversationMessagePageSize+1)}
	for rows.Next() {
		var message conversation.Message
		file, err := scanMessageFile(rows,
			&message.ID, &message.ConversationID, &message.SenderUserID, &message.SenderUsername,
			&message.ClientMessageID, &message.Kind, &message.Text, &message.CreatedAt, &message.EditedAt, &message.OriginalTextHash,
		)
		if err != nil {
			return nil, fmt.Errorf("scan conversation message: %w", err)
		}
		message.File = file
		page.Messages = append(page.Messages, message)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read conversation messages: %w", err)
	}

	if len(page.Messages) > conversationMessagePageSize {
		page.Messages = page.Messages[:conversationMessagePageSize]
		nextCursor := page.Messages[len(page.Messages)-1].ID
		page.NextCursor = &nextCursor
	}

	return page, nil
}

func (repo *ConversationMessageRepository) Create(ctx context.Context, message *conversation.Message) error {
	var id int64
	var clientMessageID *string
	var createdAt time.Time
	kind := message.Kind
	if kind == "" {
		kind = conversation.MessageKindSent
	}

	err := repo.db.QueryRowContext(ctx, `
		INSERT INTO conversations_messages (conversation_id, sender_user_id, client_message_id, kind, text, created_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id, client_message_id::text, created_at`,
		message.ConversationID,
		message.SenderUserID,
		message.ClientMessageID,
		kind,
		message.Text,
		message.CreatedAt,
	).Scan(&id, &clientMessageID, &createdAt)
	if err != nil {
		return fmt.Errorf("create conversation message: %w", err)
	}

	message.ID = id
	message.ClientMessageID = clientMessageID
	message.Kind = kind
	message.CreatedAt = createdAt
	message.EditedAt = nil
	message.OriginalTextHash = nil

	return nil
}

// edit вызывается внутри транзакции с заблокированной строкой переписки.
// Возвращает текущее сообщение и признак изменения текста.
func (repo *ConversationMessageRepository) edit(ctx context.Context, conversationID, currentUserID, messageID int64, text string, editedAt time.Time) (*conversation.Message, bool, error) {
	var message conversation.Message
	query := visibleConversationMessagesQuery + `
		AND m.id = $4
		AND m.sender_user_id = $2
		AND m.kind = $3
		AND EXISTS (
			SELECT 1 FROM conversations_members member
			WHERE member.conversation_id = m.conversation_id
			  AND member.user_id = $2
		)`

	row := repo.db.QueryRowContext(ctx, query, conversationID, currentUserID, conversation.MessageKindSent, messageID)
	file, err := scanMessageFile(row,
		&message.ID, &message.ConversationID, &message.SenderUserID, &message.SenderUsername,
		&message.ClientMessageID, &message.Kind, &message.Text, &message.CreatedAt, &message.EditedAt, &message.OriginalTextHash,
	)

	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, conversation.ErrNotFound
	}

	if err != nil {
		return nil, false, fmt.Errorf("get conversation message for editing: %w", err)
	}

	message.File = file

	if text == "" && message.File == nil {
		return nil, false, conversation.ErrMessageTextRequired
	}

	if message.Text == text {
		return &message, false, nil
	}

	originalTextHash := sha256.Sum256([]byte(message.Text))

	if err := repo.db.QueryRowContext(ctx, `
		UPDATE conversations_messages
		SET text = $1,
		    edited_at = $2,
		    original_text_hash = COALESCE(original_text_hash, $3)
		WHERE id = $4
		RETURNING edited_at, original_text_hash`, text, editedAt, originalTextHash[:], message.ID).Scan(&message.EditedAt, &message.OriginalTextHash); err != nil {
		return nil, false, fmt.Errorf("edit conversation message: %w", err)
	}

	message.Text = text

	return &message, true, nil
}

// deleteForSelf возвращает true, если добавлена запись персонального удаления.
func (repo *ConversationMessageRepository) deleteForSelf(ctx context.Context, conversationID, currentUserID, messageID int64, deletedAt time.Time) (bool, error) {
	var deletedMessageID int64

	err := repo.db.QueryRowContext(ctx, `
		INSERT INTO conversations_messages_deletions (conversation_message_id, user_id, deleted_at)
		SELECT m.id, $2, $5
		FROM conversations_messages m
			JOIN conversations c ON c.id = m.conversation_id
		WHERE m.conversation_id = $1
		  AND m.sender_user_id = $2
		  AND m.id = $3
		  AND m.kind = $4
		  AND m.deleted_at IS NULL
		  AND c.type <> $6
		  AND EXISTS (
		      SELECT 1 FROM conversations_members member
		      WHERE member.conversation_id = m.conversation_id
		        AND member.user_id = m.sender_user_id
		  )
		FOR UPDATE OF m
		ON CONFLICT (conversation_message_id, user_id) DO NOTHING
		RETURNING conversation_message_id`, conversationID, currentUserID, messageID, conversation.MessageKindSent, deletedAt, conversation.TypePersonal).Scan(&deletedMessageID)

	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}

	if err != nil {
		return false, fmt.Errorf("delete conversation message for self: %w", err)
	}

	return true, nil
}

func (repo *ConversationMessageRepository) deleteForAll(ctx context.Context, conversationID, currentUserID, messageID int64, deletedAt time.Time) (bool, error) {
	var deletedMessageID int64

	err := repo.db.QueryRowContext(ctx, `
		UPDATE conversations_messages m
		SET deleted_at = $5,
		    text = NULL,
		    original_text_hash = NULL
		WHERE m.conversation_id = $1
		  AND m.sender_user_id = $2
		  AND m.id = $3
		  AND m.kind = $4
		  AND m.deleted_at IS NULL
		  AND EXISTS (
		      SELECT 1 FROM conversations_members member
		      WHERE member.conversation_id = m.conversation_id
		        AND member.user_id = m.sender_user_id
		  )
		RETURNING m.id`, conversationID, currentUserID, messageID, conversation.MessageKindSent, deletedAt).Scan(&deletedMessageID)

	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}

	if err != nil {
		return false, fmt.Errorf("delete conversation message for all: %w", err)
	}

	return true, nil
}

func (repo *ConversationMessageRepository) checkDeletionAccess(ctx context.Context, conversationID, currentUserID, messageID int64, scope conversation.MessageDeletionScope) error {
	var conversationType conversation.Type

	err := repo.db.QueryRowContext(ctx, `
		SELECT c.type
		FROM conversations_messages m
			JOIN conversations c ON c.id = m.conversation_id
			JOIN conversations_members member ON member.conversation_id = c.id AND member.user_id = m.sender_user_id
		WHERE m.conversation_id = $1
		  AND m.sender_user_id = $2
		  AND m.id = $3
		  AND m.kind = $4`,
		conversationID, currentUserID, messageID, conversation.MessageKindSent).Scan(&conversationType)

	if errors.Is(err, sql.ErrNoRows) {
		return conversation.ErrNotFound
	}

	if err != nil {
		return fmt.Errorf("check message deletion access: %w", err)
	}

	if conversationType == conversation.TypePersonal && scope == conversation.MessageDeletionScopeSelf {
		return conversation.ErrInvalidMessageDeletionScope
	}

	return nil
}
