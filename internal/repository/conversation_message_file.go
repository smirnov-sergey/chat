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
	row := repo.db.QueryRowContext(ctx, `
		SELECT id, conversation_message_id, storage_key::text, filename, size, mime_type, file_sha256, metadata
		FROM conversations_messages_files
		WHERE conversation_message_id = $1`, messageID)
	file, err := scanMessageFile(row)

	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("find conversation message file: %w", err)
	}

	return file, nil
}

func (repo *ConversationMessageFileRepository) GetByIDForUser(ctx context.Context, conversationID, currentUserID, messageID, fileID int64) (*conversation.MessageFile, error) {
	row := repo.db.QueryRowContext(ctx, `
		SELECT f.id, f.conversation_message_id, f.storage_key::text, f.filename, f.size, f.mime_type, f.file_sha256, f.metadata
		FROM conversations_messages_files f
			JOIN conversations_messages m ON m.id = f.conversation_message_id
			JOIN conversations_members member ON member.conversation_id = m.conversation_id AND member.user_id = $2
		WHERE m.conversation_id = $1
		  AND m.id = $3
		  AND f.id = $4
		  AND m.kind = $5
		  AND m.deleted_at IS NULL
		  AND NOT EXISTS (
		      SELECT 1 FROM conversations_messages_deletions d
		      WHERE d.conversation_message_id = m.id AND d.user_id = $2
		  )`, conversationID, currentUserID, messageID, fileID, conversation.MessageKindSent)

	file, err := scanMessageFile(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, conversation.ErrMessageFileNotFound
	}

	if err != nil {
		return nil, fmt.Errorf("get conversation message file by ID for user: %w", err)
	}

	return file, nil
}

func scanMessageFile(row interface{ Scan(...any) error }, destinations ...any) (*conversation.MessageFile, error) {
	var id, messageID, size sql.NullInt64
	var storageKey, filename, mimeType sql.NullString
	var hash, metadata []byte

	if err := row.Scan(append(destinations, &id, &messageID, &storageKey, &filename,
		&size, &mimeType, &hash, &metadata)...); err != nil {
		return nil, err
	}

	if !id.Valid {
		return nil, nil
	}

	file := conversation.MessageFile{
		ID: id.Int64, ConversationMessageID: messageID.Int64, StorageKey: storageKey.String,
		Filename: filename.String, Size: size.Int64, MimeType: mimeType.String, FileSHA256: hash,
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
