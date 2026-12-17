package repository

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"chat/internal/model/conversation"
)

const conversationMessagePageSize = 50

const conversationMessagesQuery = `
	SELECT m.id, m.conversation_id, m.sender_user_id, u.username, m.kind, m.text, m.created_at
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
			&message.Kind, &message.Text, &message.CreatedAt,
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
	var createdAt time.Time
	kind := message.Kind
	if kind == "" {
		kind = conversation.MessageKindSent
	}

	err := repo.db.QueryRowContext(ctx, `
		INSERT INTO conversations_messages (conversation_id, sender_user_id, kind, text, created_at)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id, created_at`,
		message.ConversationID,
		message.SenderUserID,
		kind,
		message.Text,
		message.CreatedAt,
	).Scan(&id, &createdAt)
	if err != nil {
		return fmt.Errorf("create conversation message: %w", err)
	}

	message.ID = id
	message.Kind = kind
	message.CreatedAt = createdAt

	return nil
}
