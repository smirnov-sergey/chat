package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"chat/internal/model/conversation"
)

type ConversationMessageFileRepository struct {
	db rowQueryer
}

func NewConversationMessageFileRepository(db rowQueryer) *ConversationMessageFileRepository {
	return &ConversationMessageFileRepository{db: db}
}

func (repo *ConversationMessageFileRepository) Create(ctx context.Context, file *conversation.MessageFile) error {
	metadata, err := json.Marshal(file.Metadata)
	if err != nil {
		return fmt.Errorf("encode message file metadata: %w", err)
	}

	var id int64
	err = repo.db.QueryRowContext(ctx, `
		INSERT INTO conversations_messages_files (conversation_message_id, storage_key, filename, size, mime_type, file_sha256, metadata)
		VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb)
		RETURNING id`,
		file.ConversationMessageID, file.StorageKey, file.Filename, file.Size, file.MimeType, file.FileSHA256, string(metadata),
	).Scan(&id)

	if err != nil {
		return fmt.Errorf("create conversation message file: %w", err)
	}

	file.ID = id

	return nil
}

// FindByMessageID возвращает nil, если сообщение не имеет файла.
func (repo *ConversationMessageFileRepository) FindByMessageID(ctx context.Context, messageID int64) (*conversation.MessageFile, error) {
	var file conversation.MessageFile
	var metadata []byte

	err := repo.db.QueryRowContext(ctx, `
		SELECT id, conversation_message_id, storage_key::text, filename, size, mime_type, file_sha256, metadata
		FROM conversations_messages_files
		WHERE conversation_message_id = $1`, messageID).Scan(
		&file.ID, &file.ConversationMessageID, &file.StorageKey, &file.Filename, &file.Size, &file.MimeType, &file.FileSHA256, &metadata,
	)

	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("find conversation message file: %w", err)
	}

	if err := json.Unmarshal(metadata, &file.Metadata); err != nil {
		return nil, fmt.Errorf("decode message file metadata: %w", err)
	}

	return &file, nil
}

// DeleteByMessageID возвращает ключ удалённого файла или nil, если файла нет.
func (repo *ConversationMessageFileRepository) DeleteByMessageID(ctx context.Context, messageID int64) (*string, error) {
	var storageKey string
	err := repo.db.QueryRowContext(ctx, `
		DELETE FROM conversations_messages_files
		WHERE conversation_message_id = $1
		RETURNING storage_key::text`, messageID).Scan(&storageKey)

	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("delete conversation message file: %w", err)
	}

	return &storageKey, nil
}
