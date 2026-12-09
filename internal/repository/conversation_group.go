package repository

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"chat/internal/model/conversation"
)

const maxGroupMembers = 50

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

	if count > maxGroupMembers {
		return nil, conversation.ErrMemberLimit
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit group members: %w", err)
	}

	return addedUserIDs, nil
}

func (store *ConversationGroupStore) CreateInvitations(ctx context.Context, conversationID, currentUserID int64, userIDs []int64, createdAt time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if conversationID <= 0 || currentUserID <= 0 {
		return conversation.ErrNotFound
	}

	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return fmt.Errorf("begin group invitations transaction: %w", err)
	}
	defer tx.Rollback()

	conversationRepository := NewConversationRepository(tx)
	if err := conversationRepository.lockGroupForOwner(ctx, conversationID, currentUserID); err != nil {
		return err
	}

	if err := conversationRepository.createGroupInvitations(ctx, conversationID, userIDs, createdAt); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit group invitations: %w", err)
	}

	return nil
}

// RespondToInvitation возвращает признак нового участия в группе.
func (store *ConversationGroupStore) RespondToInvitation(ctx context.Context, conversationID, currentUserID int64, response conversation.InvitationStatus) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}

	if conversationID <= 0 || currentUserID <= 0 {
		return false, conversation.ErrInvitationNotFound
	}

	if response != conversation.InvitationStatusAccepted && response != conversation.InvitationStatusDeclined {
		return false, conversation.ErrInvalidInvitationResponse
	}

	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return false, fmt.Errorf("begin group invitation response transaction: %w", err)
	}
	defer tx.Rollback()

	conversationRepository := NewConversationRepository(tx)
	if err := conversationRepository.lockByID(ctx, conversationID); err != nil {
		if errors.Is(err, conversation.ErrNotFound) {
			return false, conversation.ErrInvitationNotFound
		}
		return false, err
	}

	updated, err := conversationRepository.updatePendingGroupInvitation(ctx, conversationID, currentUserID, response)
	if err != nil {
		return false, err
	}

	if !updated {
		status, err := conversationRepository.getGroupInvitationStatus(ctx, conversationID, currentUserID)
		if err != nil {
			return false, err
		}

		if status != response {
			return false, conversation.ErrInvitationAlreadyAnswered
		}

		return false, nil
	}

	var joined bool
	if response == conversation.InvitationStatusAccepted {
		joined, err = conversationRepository.addGroupMember(ctx, conversationID, currentUserID)
		if err != nil {
			return false, err
		}
	}

	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit group invitation response: %w", err)
	}

	return joined, nil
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

// JoinByInvite возвращает группу и признак нового участия.
func (store *ConversationGroupStore) JoinByInvite(ctx context.Context, currentUserID int64, tokenHash []byte) (*conversation.Group, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}

	if currentUserID <= 0 || len(tokenHash) != sha256.Size {
		return nil, false, conversation.ErrNotFound
	}

	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, false, fmt.Errorf("begin group join transaction: %w", err)
	}
	defer tx.Rollback()

	conversationRepository := NewConversationRepository(tx)
	conversationID, err := conversationRepository.lockGroupByInvite(ctx, tokenHash)
	if err != nil {
		return nil, false, err
	}

	// Ссылка могла измениться, пока транзакция ждала блокировку переписки.
	group, err := conversationRepository.getGroupByInvite(ctx, conversationID, tokenHash)
	if err != nil {
		return nil, false, err
	}

	joined, err := conversationRepository.addGroupMember(ctx, conversationID, currentUserID)
	if err != nil {
		return nil, false, err
	}

	if _, err := conversationRepository.updatePendingGroupInvitation(ctx, conversationID, currentUserID, conversation.InvitationStatusAccepted); err != nil {
		return nil, false, err
	}

	if err := tx.Commit(); err != nil {
		return nil, false, fmt.Errorf("commit group join: %w", err)
	}

	return group, joined, nil
}

// addGroupMember вызывается в транзакции под блокировкой переписки.
func (repo *ConversationRepository) addGroupMember(ctx context.Context, conversationID, userID int64) (bool, error) {
	addedUserIDs, err := repo.addMembers(ctx, conversationID, []int64{userID})
	if err != nil || len(addedUserIDs) == 0 {
		return false, err
	}

	count, err := repo.countMembers(ctx, conversationID)
	if err != nil {
		return false, err
	}

	if count > maxGroupMembers {
		return false, conversation.ErrMemberLimit
	}

	return true, nil
}
