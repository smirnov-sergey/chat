package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"chat/internal/model/conversation"
)

const conversationMessagePageSize = 50

const conversationMessagesQuery = `
	SELECT m.id, m.conversation_id, m.sender_user_id, u.username, m.client_message_id::text, m.kind, m.text, m.created_at
	FROM conversations_messages AS m
		JOIN users AS u ON u.id = m.sender_user_id
	WHERE m.conversation_id = $1`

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
func (repo *ConversationMessageRepository) FindByClientMessageID(ctx context.Context, conversationID, senderUserID int64, clientMessageID string) (*conversation.Message, error) {
	query := conversationMessagesQuery + " AND m.sender_user_id = $2 AND m.client_message_id = $3"
	var message conversation.Message

	err := repo.db.QueryRowContext(ctx, query, conversationID, senderUserID, clientMessageID).Scan(
		&message.ID, &message.ConversationID, &message.SenderUserID, &message.SenderUsername,
		&message.ClientMessageID, &message.Kind, &message.Text, &message.CreatedAt,
	)

	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("find conversation message by client ID: %w", err)
	}

	return &message, nil
}

func (repo *ConversationMessageRepository) List(ctx context.Context, conversationID int64, beforeID *int64) (*conversation.MessagePage, error) {
	if beforeID != nil {
		query := conversationMessagesQuery + " AND m.id < $2 ORDER BY m.id DESC LIMIT $3"
		return repo.listPage(ctx, query, conversationID, *beforeID, conversationMessagePageSize+1)
	}

	query := conversationMessagesQuery + " ORDER BY m.id DESC LIMIT $2"
	return repo.listPage(ctx, query, conversationID, conversationMessagePageSize+1)
}

func (repo *ConversationMessageRepository) ListAfter(ctx context.Context, conversationID, afterID int64) (*conversation.MessagePage, error) {
	query := conversationMessagesQuery + " AND m.id > $2 ORDER BY m.id ASC LIMIT $3"
	return repo.listPage(ctx, query, conversationID, afterID, conversationMessagePageSize+1)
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
		if err := rows.Scan(
			&message.ID, &message.ConversationID, &message.SenderUserID, &message.SenderUsername,
			&message.ClientMessageID, &message.Kind, &message.Text, &message.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan conversation message: %w", err)
		}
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

	return nil
}
