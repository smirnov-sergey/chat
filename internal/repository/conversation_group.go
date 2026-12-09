package repository

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"chat/internal/model/conversation"
)

type ConversationGroupStore struct {
	db *sql.DB
}

func NewConversationGroupStore(db *sql.DB) *ConversationGroupStore {
	return &ConversationGroupStore{db: db}
}

func (store *ConversationGroupStore) Create(ctx context.Context, name string, ownerUserID int64, userIDs []int64, createdAt time.Time) (*conversation.Group, error) {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin conversation group transaction: %w", err)
	}
	defer tx.Rollback()

	conversationRepository := NewConversationRepository(tx)
	group := conversation.Group{
		Conversation: conversation.Conversation{Type: conversation.TypeGroup, CreatedAt: createdAt},
		OwnerUserID:  ownerUserID,
		Name:         name,
	}

	if err := conversationRepository.Create(ctx, &group.Conversation); err != nil {
		return nil, err
	}

	if err := conversationRepository.createMembers(ctx, group.ID, userIDs); err != nil {
		return nil, err
	}

	if err := conversationRepository.createGroup(ctx, &group); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit group conversation: %w", err)
	}

	return &group, nil
}

func (store *ConversationGroupStore) AddMembers(ctx context.Context, conversationID, currentUserID int64, userIDs []int64) ([]int64, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if conversationID <= 0 || currentUserID <= 0 {
		return nil, conversation.ErrNotFound
	}

	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, fmt.Errorf("begin group members transaction: %w", err)
	}
	defer tx.Rollback()

	conversationRepository := NewConversationRepository(tx)
	if err := conversationRepository.lockGroupForOwner(ctx, conversationID, currentUserID); err != nil {
		return nil, err
	}

	addedUserIDs, err := conversationRepository.addMembers(ctx, conversationID, userIDs)
	if err != nil {
		return nil, err
	}

	count, err := conversationRepository.countMembers(ctx, conversationID)
	if err != nil {
		return nil, err
	}

	if count > 50 {
		return nil, conversation.ErrMemberLimit
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit group members: %w", err)
	}

	return addedUserIDs, nil
}

func (store *ConversationGroupStore) RemoveMember(ctx context.Context, conversationID, currentUserID, memberUserID int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if conversationID <= 0 || currentUserID <= 0 || memberUserID <= 0 {
		return conversation.ErrNotFound
	}

	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return fmt.Errorf("begin group member removal transaction: %w", err)
	}
	defer tx.Rollback()

	conversationRepository := NewConversationRepository(tx)
	if err := conversationRepository.lockByID(ctx, conversationID); err != nil {
		return err
	}

	group, err := conversationRepository.GetGroupByIDForUser(ctx, conversationID, currentUserID)
	if err != nil {
		return err
	}

	if currentUserID != memberUserID && group.OwnerUserID != currentUserID {
		return conversation.ErrOwnerRequired
	}

	if group.OwnerUserID == memberUserID {
		return conversation.ErrOwnerCannotLeave
	}

	if err := conversationRepository.removeMember(ctx, conversationID, memberUserID); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit group member removal: %w", err)
	}

	return nil
}

func (store *ConversationGroupStore) SetInviteTokenHash(ctx context.Context, conversationID, currentUserID int64, tokenHash []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if conversationID <= 0 || currentUserID <= 0 {
		return conversation.ErrNotFound
	}

	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return fmt.Errorf("begin group invite transaction: %w", err)
	}
	defer tx.Rollback()

	conversationRepository := NewConversationRepository(tx)
	if err := conversationRepository.lockGroupForOwner(ctx, conversationID, currentUserID); err != nil {
		return err
	}

	if err := conversationRepository.setGroupInviteTokenHash(ctx, conversationID, tokenHash); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit group invite: %w", err)
	}

	return nil
}
