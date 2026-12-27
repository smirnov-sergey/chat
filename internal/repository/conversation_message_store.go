package repository

import (
	"bytes"
	"context"
	"crypto/sha256"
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

func (store *ConversationMessageStore) Create(ctx context.Context, conversationID, currentUserID int64, text string, clientMessageID string, file *conversation.MessageFile, mentionedUsernames ...string) (*conversation.MessageResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if conversationID <= 0 || currentUserID <= 0 {
		return nil, conversation.ErrNotFound
	}

	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, fmt.Errorf("begin conversation message transaction: %w", err)
	}
	defer tx.Rollback()

	conversationRepository := NewConversationRepository(tx)
	if err := conversationRepository.lockByID(ctx, conversationID); err != nil {
		return nil, err
	}

	userIDs, err := conversationRepository.listMemberIDs(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(userIDs, currentUserID) {
		return nil, conversation.ErrNotFound
	}

	messageRepository := NewConversationMessageRepository(tx)
	fileRepository := NewConversationMessageFileRepository(tx)
	existing, err := messageRepository.FindByClientMessageID(ctx, conversationID, currentUserID, clientMessageID)
	if err != nil {
		return nil, err
	}

	if existing != nil {
		matches := existing.Text == text
		if existing.OriginalTextHash != nil {
			hash := sha256.Sum256([]byte(text))
			matches = bytes.Equal(existing.OriginalTextHash, hash[:])
		}

		if !matches {
			return nil, conversation.ErrClientMessageIDConflict
		}

		existing.File, err = fileRepository.FindByMessageID(ctx, existing.ID)
		if err != nil {
			return nil, err
		}

		if existing.File == nil && file != nil {
			return nil, conversation.ErrClientMessageIDConflict
		}

		if existing.File != nil && file == nil {
			return nil, conversation.ErrClientMessageIDConflict
		}

		if file != nil {
			if existing.File.Filename != file.Filename || !bytes.Equal(existing.File.FileSHA256, file.FileSHA256) {
				return nil, conversation.ErrClientMessageIDConflict
			}
		}

		if err := tx.Commit(); err != nil {
			return nil, fmt.Errorf("commit conversation message retry: %w", err)
		}

		return &conversation.MessageResult{Message: existing, UserIDs: userIDs}, nil
	}

	message := &conversation.Message{
		ConversationID:  conversationID,
		SenderUserID:    currentUserID,
		ClientMessageID: &clientMessageID,
		Text:            text,
		CreatedAt:       time.Now().UTC(),
	}

	if err := messageRepository.Create(ctx, message); err != nil {
		return nil, err
	}

	if file != nil {
		createdFile := *file
		createdFile.ConversationMessageID = message.ID
		if err := fileRepository.Create(ctx, &createdFile); err != nil {
			return nil, err
		}
		message.File = &createdFile
	}

	if err := NewTaskQueueRepository(tx).EnqueueUserMentions(ctx, conversationID, message.ID, mentionedUsernames); err != nil {
		return nil, err
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit conversation message: %w: %w", conversation.ErrMessageCommitUnknown, err)
	}

	return &conversation.MessageResult{Message: message, UserIDs: userIDs}, nil
}

// Edit изменяет текст собственного сообщения в транзакции.
// Возвращает текущих участников после commit, если текст изменился.
func (store *ConversationMessageStore) Edit(ctx context.Context, conversationID, currentUserID, messageID int64, text string, editedAt time.Time, mentionedUsernames ...string) (*conversation.MessageResult, error) {
	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, fmt.Errorf("begin message editing transaction: %w", err)
	}
	defer tx.Rollback()

	conversations := NewConversationRepository(tx)
	if err := conversations.lockByID(ctx, conversationID); err != nil {
		return nil, err
	}

	message, changed, err := NewConversationMessageRepository(tx).edit(ctx, conversationID, currentUserID, messageID, text, editedAt)
	if err != nil {
		return nil, err
	}

	var userIDs []int64
	if changed {
		queue := NewTaskQueueRepository(tx)
		// Сначала удаляем устаревшие задачи, в том числе уже взятые в обработку.
		// После ожидания блокировок удаляем созданные ими уведомления.
		if err := queue.deleteUserMentionTasks(ctx, messageID, mentionedUsernames); err != nil {
			return nil, err
		}

		if err := NewNotificationRepository(tx).deleteUserMentionNotifications(ctx, messageID, mentionedUsernames); err != nil {
			return nil, err
		}

		if err := queue.EnqueueUserMentions(ctx, conversationID, messageID, mentionedUsernames); err != nil {
			return nil, err
		}

		userIDs, err = conversations.listMemberIDs(ctx, conversationID)
		if err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit message editing: %w", err)
	}

	return &conversation.MessageResult{Message: message, UserIDs: userIDs}, nil
}

// Delete проверяет право на удаление и выполняет его в одной транзакции.
// Возвращает ID пользователей и ключ удалённого файла после commit.
// При повторном удалении возвращает nil без ошибки.
func (store *ConversationMessageStore) Delete(ctx context.Context, conversationID, currentUserID, messageID int64, scope conversation.MessageDeletionScope, deletedAt time.Time) (*conversation.MessageDeletionResult, error) {
	if scope != conversation.MessageDeletionScopeSelf && scope != conversation.MessageDeletionScopeAll {
		return nil, conversation.ErrInvalidMessageDeletionScope
	}
	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, fmt.Errorf("begin message deletion transaction: %w", err)
	}
	defer tx.Rollback()

	conversationRepository := NewConversationRepository(tx)
	if err := conversationRepository.lockByID(ctx, conversationID); err != nil {
		return nil, err
	}

	messages := NewConversationMessageRepository(tx)
	var changed bool

	if scope == conversation.MessageDeletionScopeSelf {
		changed, err = messages.deleteForSelf(ctx, conversationID, currentUserID, messageID, deletedAt)
	} else {
		changed, err = messages.deleteForAll(ctx, conversationID, currentUserID, messageID, deletedAt)
	}

	if err != nil {
		return nil, err
	}

	if !changed {
		// Отличаем повторное удаление от отсутствия прав или недопустимой области удаления.
		return nil, messages.checkDeletionAccess(ctx, conversationID, currentUserID, messageID, scope)
	}

	userIDs := []int64{currentUserID}
	var storageKey *string
	if scope == conversation.MessageDeletionScopeAll {
		storageKey, err = NewConversationMessageFileRepository(tx).DeleteByMessageID(ctx, messageID)
		if err != nil {
			return nil, err
		}
		// Сначала удаляем задачи и дожидаемся завершения уже запущенной обработки.
		// Следующий запрос увидит и уведомления, созданные этой обработкой.
		if err := NewTaskQueueRepository(tx).deleteUserMentionTasks(ctx, messageID, nil); err != nil {
			return nil, err
		}

		if err := NewNotificationRepository(tx).deleteUserMentionNotifications(ctx, messageID, nil); err != nil {
			return nil, err
		}

		userIDs, err = conversationRepository.listMemberIDs(ctx, conversationID)
		if err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit message deletion: %w", err)
	}

	return &conversation.MessageDeletionResult{UserIDs: userIDs, StorageKey: storageKey}, nil
}

// AdvanceReadMarker возвращает ID пользователей для обновления списков после commit.
// Если отметка не продвинулась, возвращает nil.
func (store *ConversationMessageStore) AdvanceReadMarker(ctx context.Context, conversationID, currentUserID, messageID int64) ([]int64, error) {
	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, fmt.Errorf("begin read marker transaction: %w", err)
	}
	defer tx.Rollback()

	var lastReadID sql.NullInt64

	// Удалённая запись остаётся допустимой позицией истории для подтверждения чтения.
	// Клиент мог прочитать сообщение до его удаления.
	err = tx.QueryRowContext(ctx, `
		SELECT m.last_read_message_id
		FROM conversations_members m
			JOIN conversations_messages cm ON cm.conversation_id = m.conversation_id AND cm.id = $3
		WHERE m.conversation_id = $1
		  AND m.user_id = $2
		FOR NO KEY UPDATE OF m`, conversationID, currentUserID, messageID).Scan(&lastReadID)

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

	userIDs, err := NewConversationRepository(tx).listMemberIDs(ctx, conversationID)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit read marker: %w", err)
	}

	return userIDs, nil
}
