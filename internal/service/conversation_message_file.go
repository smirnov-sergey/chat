package service

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"

	"chat/internal/model/conversation"
	"chat/internal/validation"

	"github.com/google/uuid"
)

func (s *ConversationMessageService) saveMessageFile(ctx context.Context, conversationID, currentUserID int64, upload *conversation.MessageFileUpload) (*conversation.MessageFile, error) {
	if _, err := s.access.GetByIDForUser(ctx, conversationID, currentUserID); err != nil {
		return nil, fmt.Errorf("get conversation for file upload: %w", err)
	}

	file, err := validation.ValidateUpload(upload.Filename, upload.File, s.maxFileSize)
	if err != nil {
		return nil, err
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	file.StorageKey = uuid.NewString()
	hash := sha256.New()

	size, err := s.fileStorage.Save(file.StorageKey, io.TeeReader(upload.File, hash))
	if err != nil {
		return nil, fmt.Errorf("save message file: %w", err)
	}

	if err := ctx.Err(); err != nil {
		_ = s.fileStorage.Delete(file.StorageKey)
		return nil, err
	}

	if size != file.Size {
		_ = s.fileStorage.Delete(file.StorageKey)
		return nil, errors.New("file size changed during upload")
	}

	file.FileSHA256 = hash.Sum(nil)
	return file, nil
}
