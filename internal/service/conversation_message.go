package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"chat/internal/model/conversation"
	"chat/internal/validation"
)

type ConversationMessageAccess interface {
	GetByIDForUser(ctx context.Context, conversationID, currentUserID int64) (*conversation.Conversation, error)
}

type ConversationMessageRepository interface {
	List(ctx context.Context, conversationID, currentUserID int64, beforeID *int64) (*conversation.MessagePage, error)
	ListAfter(ctx context.Context, conversationID, currentUserID, afterID int64) (*conversation.MessagePage, error)
	Search(ctx context.Context, conversationID, currentUserID int64, text string, beforeID *int64) (*conversation.MessagePage, error)
	ListGroupMessageReaders(ctx context.Context, conversationID, currentUserID, messageID int64) ([]conversation.GroupMember, error)
}

type ConversationMessageStore interface {
	Create(ctx context.Context, conversationID, currentUserID int64, text string, clientMessageID string, file *conversation.MessageFile, mentionedUsernames ...string) (*conversation.MessageResult, error)
	Edit(ctx context.Context, conversationID, currentUserID, messageID int64, text string, editedAt time.Time, mentionedUsernames ...string) (*conversation.MessageResult, error)
	AdvanceReadMarker(ctx context.Context, conversationID, currentUserID, messageID int64) ([]int64, error)
	Delete(ctx context.Context, conversationID, currentUserID, messageID int64, scope conversation.MessageDeletionScope, deletedAt time.Time) (*conversation.MessageDeletionResult, error)
}

type ConversationMessageFileRepository interface {
	GetByIDForUser(ctx context.Context, conversationID, currentUserID, messageID, fileID int64) (*conversation.MessageFile, error)
}

type ConversationMessageFileStorage interface {
	Save(storageKey string, src io.Reader) (int64, error)
	Open(storageKey string) (io.ReadSeekCloser, error)
	Delete(storageKey string) error
}

type ConversationMessageNotifier interface {
	Notify(conversationID int64)
	NotifyLists(userIDs []int64)
	NotifyMessageDeletions(conversationID int64, userIDs []int64)
	NotifyMessageEdits(conversationID int64, userIDs []int64)
}

type ConversationMessageService struct {
	access         ConversationMessageAccess
	repository     ConversationMessageRepository
	fileRepository ConversationMessageFileRepository
	store          ConversationMessageStore
	notifier       ConversationMessageNotifier
	fileStorage    ConversationMessageFileStorage
	maxFileSize    int64
	logger         *slog.Logger
}

func NewConversationMessageService(
	access ConversationMessageAccess,
	repository ConversationMessageRepository,
	fileRepository ConversationMessageFileRepository,
	store ConversationMessageStore,
	notifier ConversationMessageNotifier,
	fileStorage ConversationMessageFileStorage,
	maxFileSize int64,
	logger *slog.Logger,
) *ConversationMessageService {
	return &ConversationMessageService{
		access: access, repository: repository, fileRepository: fileRepository, store: store, notifier: notifier,
		fileStorage: fileStorage, maxFileSize: maxFileSize, logger: logger,
	}
}

func (s *ConversationMessageService) List(ctx context.Context, conversationID, currentUserID int64, beforeID *int64) (*conversation.MessagePage, error) {
	if err := s.checkHistoryAccess(ctx, conversationID, currentUserID); err != nil {
		return nil, err
	}

	if beforeID != nil && *beforeID <= 0 {
		return nil, conversation.ErrInvalidCursor
	}

	page, err := s.repository.List(ctx, conversationID, currentUserID, beforeID)
	if err != nil {
		return nil, fmt.Errorf("list conversation messages: %w", err)
	}

	return page, nil
}

func (s *ConversationMessageService) ListAfter(ctx context.Context, conversationID, currentUserID, afterID int64) (*conversation.MessagePage, error) {
	if err := s.checkHistoryAccess(ctx, conversationID, currentUserID); err != nil {
		return nil, err
	}

	if afterID < 0 {
		return nil, conversation.ErrInvalidAfterCursor
	}

	page, err := s.repository.ListAfter(ctx, conversationID, currentUserID, afterID)
	if err != nil {
		return nil, fmt.Errorf("list conversation messages after cursor: %w", err)
	}

	return page, nil
}

func (s *ConversationMessageService) Search(ctx context.Context, conversationID, currentUserID int64, query string, beforeID *int64) (*conversation.MessagePage, error) {
	if err := s.checkHistoryAccess(ctx, conversationID, currentUserID); err != nil {
		return nil, err
	}

	query = strings.TrimSpace(query)
	if err := validation.ValidateMessageSearchQuery(query); err != nil {
		return nil, err
	}

	if beforeID != nil && *beforeID <= 0 {
		return nil, conversation.ErrInvalidCursor
	}

	page, err := s.repository.Search(ctx, conversationID, currentUserID, query, beforeID)
	if err != nil {
		return nil, fmt.Errorf("search conversation messages: %w", err)
	}

	return page, nil
}

func (s *ConversationMessageService) ListGroupMessageReaders(ctx context.Context, conversationID, currentUserID, messageID int64) ([]conversation.GroupMember, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if conversationID <= 0 || currentUserID <= 0 || messageID <= 0 {
		return nil, conversation.ErrNotFound
	}

	readers, err := s.repository.ListGroupMessageReaders(ctx, conversationID, currentUserID, messageID)
	if err != nil {
		return nil, fmt.Errorf("list group message readers: %w", err)
	}

	return readers, nil
}

func (s *ConversationMessageService) checkHistoryAccess(ctx context.Context, conversationID, currentUserID int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if conversationID <= 0 || currentUserID <= 0 {
		return conversation.ErrNotFound
	}

	if _, err := s.access.GetByIDForUser(ctx, conversationID, currentUserID); err != nil {
		return fmt.Errorf("get conversation for message history: %w", err)
	}

	return ctx.Err()
}

func (s *ConversationMessageService) Create(ctx context.Context, conversationID, currentUserID int64, text string, clientMessageID string, upload *conversation.MessageFileUpload) (*conversation.Message, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if conversationID <= 0 || currentUserID <= 0 {
		return nil, conversation.ErrNotFound
	}

	if upload == nil || text != "" {
		if err := validation.ValidateConversationMessageText(text); err != nil {
			return nil, err
		}
	}

	if err := validation.ValidateClientMessageID(clientMessageID); err != nil {
		return nil, err
	}

	var file *conversation.MessageFile
	if upload != nil {
		var err error
		file, err = s.saveMessageFile(ctx, conversationID, currentUserID, upload)
		if err != nil {
			return nil, err
		}
	}

	mentionedUsernames := extractMentionUsernames(text)
	result, err := s.store.Create(ctx, conversationID, currentUserID, text, clientMessageID, file, mentionedUsernames...)
	if err != nil {
		if file != nil {
			if errors.Is(err, conversation.ErrMessageCommitUnknown) {
				s.logger.Warn("message file commit outcome is unknown", "conversation_id", conversationID, "storage_key", file.StorageKey)
			} else {
				_ = s.fileStorage.Delete(file.StorageKey)
			}
		}
		return nil, fmt.Errorf("create conversation message: %w", err)
	}
	if file != nil && result.Message.File.StorageKey != file.StorageKey {
		_ = s.fileStorage.Delete(file.StorageKey)
	}

	s.notifier.Notify(conversationID)
	s.notifier.NotifyLists(result.UserIDs)

	return result.Message, nil
}

func (s *ConversationMessageService) Edit(ctx context.Context, conversationID, currentUserID, messageID int64, text string) (*conversation.Message, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if conversationID <= 0 || currentUserID <= 0 || messageID <= 0 {
		return nil, conversation.ErrNotFound
	}

	if text != "" {
		if err := validation.ValidateConversationMessageText(text); err != nil {
			return nil, err
		}
	}

	mentionedUsernames := extractMentionUsernames(text)

	result, err := s.store.Edit(ctx, conversationID, currentUserID, messageID, text, time.Now().UTC(), mentionedUsernames...)

	if errors.Is(err, conversation.ErrMessageTextRequired) {
		return nil, validation.ErrInvalidConversationMessageText
	}

	if err != nil {
		return nil, fmt.Errorf("edit conversation message: %w", err)
	}

	if len(result.UserIDs) > 0 {
		s.notifier.NotifyMessageEdits(conversationID, result.UserIDs)
		s.notifier.NotifyLists(result.UserIDs)
	}

	return result.Message, nil
}

func (s *ConversationMessageService) AdvanceReadMarker(ctx context.Context, conversationID, currentUserID, messageID int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if conversationID <= 0 || currentUserID <= 0 || messageID <= 0 {
		return conversation.ErrNotFound
	}

	userIDs, err := s.store.AdvanceReadMarker(ctx, conversationID, currentUserID, messageID)
	if err != nil {
		return fmt.Errorf("mark conversation read: %w", err)
	}

	if len(userIDs) > 0 {
		s.notifier.NotifyLists(userIDs)
	}

	return nil
}

func (s *ConversationMessageService) Delete(ctx context.Context, conversationID, currentUserID, messageID int64, scope conversation.MessageDeletionScope) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if conversationID <= 0 || currentUserID <= 0 || messageID <= 0 {
		return conversation.ErrNotFound
	}

	if scope != conversation.MessageDeletionScopeSelf && scope != conversation.MessageDeletionScopeAll {
		return conversation.ErrInvalidMessageDeletionScope
	}

	result, err := s.store.Delete(ctx, conversationID, currentUserID, messageID, scope, time.Now().UTC())
	if err != nil {
		return fmt.Errorf("delete conversation message: %w", err)
	}

	if result == nil {
		return nil
	}

	if result.StorageKey != nil {
		_ = s.fileStorage.Delete(*result.StorageKey)
	}

	if len(result.UserIDs) > 0 {
		s.notifier.NotifyMessageDeletions(conversationID, result.UserIDs)
		s.notifier.NotifyLists(result.UserIDs)
	}

	return nil
}
