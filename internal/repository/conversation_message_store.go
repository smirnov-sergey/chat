package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"chat/internal/model/conversation"
)

type ConversationMessageStore struct {
	db *sql.DB
}

func NewConversationMessageStore(db *sql.DB) *ConversationMessageStore {
	return &ConversationMessageStore{db: db}
}

func (store *ConversationMessageStore) Create(ctx context.Context, conversationID, currentUserID int64, text string, clientMessageID string, mentionedUsernames ...string) (*conversation.Message, []int64, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}

	if conversationID <= 0 || currentUserID <= 0 {
		return nil, nil, conversation.ErrNotFound
	}

	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, nil, fmt.Errorf("begin conversation message transaction: %w", err)
	}
	defer tx.Rollback()

	conversationRepository := NewConversationRepository(tx)
	if err := conversationRepository.lockByID(ctx, conversationID); err != nil {
		return nil, nil, err
	}

	userIDs, err := conversationRepository.listMemberIDs(ctx, conversationID)
	if err != nil {
		return nil, nil, err
	}
	if !slices.Contains(userIDs, currentUserID) {
		return nil, nil, conversation.ErrNotFound
	}

	messageRepository := NewConversationMessageRepository(tx)
	existing, err := messageRepository.FindByClientMessageID(ctx, conversationID, currentUserID, clientMessageID)
	if err != nil {
		return nil, nil, err
	}

	if existing != nil {
		if existing.Text != text {
			return nil, nil, conversation.ErrClientMessageIDConflict
		}

		if err := tx.Commit(); err != nil {
			return nil, nil, fmt.Errorf("commit conversation message retry: %w", err)
		}

		return existing, userIDs, nil
	}

	message := &conversation.Message{
		ConversationID:  conversationID,
		SenderUserID:    currentUserID,
		ClientMessageID: &clientMessageID,
		Text:            text,
		CreatedAt:       time.Now().UTC(),
	}

	if err := messageRepository.Create(ctx, message); err != nil {
		return nil, nil, err
	}

	if err := NewTaskQueueRepository(tx).EnqueueUserMentions(ctx, conversationID, message.ID, mentionedUsernames); err != nil {
		return nil, nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, nil, fmt.Errorf("commit conversation message: %w", err)
	}

	return message, userIDs, nil
}

// AdvanceReadMarker возвращает ID пользователей для обновления списков после commit.
// Если отметка не продвинулась, возвращает nil.
func (store *ConversationMessageStore) AdvanceReadMarker(ctx context.Context, conversationID, currentUserID, messageID int64) ([]int64, error) {
	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, fmt.Errorf("begin read marker transaction: %w", err)
	}
	defer tx.Rollback()

	var lastReadID, peerUserID sql.NullInt64

	err = tx.QueryRowContext(ctx, `
		SELECT m.last_read_message_id, peer.user_id
		FROM conversations_members m
			JOIN conversations_messages cm ON cm.conversation_id = m.conversation_id AND cm.id = $3
			JOIN conversations c ON c.id = m.conversation_id
			LEFT JOIN conversations_direct d ON d.conversation_id = c.id AND c.type = 'direct'
			LEFT JOIN conversations_members peer ON peer.conversation_id = d.conversation_id AND peer.user_id = CASE
				WHEN d.low_user_id = m.user_id THEN d.high_user_id
				WHEN d.high_user_id = m.user_id THEN d.low_user_id
			END
		WHERE m.conversation_id = $1
		  AND m.user_id = $2
		FOR NO KEY UPDATE OF m`, conversationID, currentUserID, messageID).Scan(&lastReadID, &peerUserID)

	if errors.Is(err, sql.ErrNoRows) {
		return nil, conversation.ErrNotFound
	}

	if err != nil {
		return nil, fmt.Errorf("lock conversation read marker: %w", err)
	}

	if lastReadID.Valid && lastReadID.Int64 >= messageID {
		return nil, nil
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE conversations_members
		SET last_read_message_id = $3
		WHERE conversation_id = $1
		  AND user_id = $2`, conversationID, currentUserID, messageID); err != nil {
		return nil, fmt.Errorf("advance conversation read marker: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit read marker: %w", err)
	}

	userIDs := []int64{currentUserID}
	if peerUserID.Valid {
		userIDs = append(userIDs, peerUserID.Int64)
	}
	return userIDs, nil
}
