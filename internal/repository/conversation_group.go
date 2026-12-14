package repository

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"chat/internal/model/conversation"
	"chat/internal/model/notification"
)

const maxGroupMembers = 50

type ConversationGroupStore struct {
	db *sql.DB
}

func NewConversationGroupStore(db *sql.DB) *ConversationGroupStore {
	return &ConversationGroupStore{db: db}
}

func (store *ConversationGroupStore) Create(ctx context.Context, name string, ownerUserID int64, inviteeIDs []int64, createdAt time.Time) (*conversation.Group, error) {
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

	if err := conversationRepository.createMembers(ctx, group.ID, []int64{ownerUserID}); err != nil {
		return nil, err
	}

	if err := conversationRepository.createGroup(ctx, &group); err != nil {
		return nil, err
	}

	newInviteeUserIDs, err := conversationRepository.createGroupInvitations(ctx, group.ID, inviteeIDs, group.CreatedAt)
	if err != nil {
		return nil, err
	}

	if len(newInviteeUserIDs) > 0 {
		if err := conversationRepository.createGroupInvitationNotifications(ctx, group.ID, newInviteeUserIDs, group.CreatedAt); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit group conversation: %w", err)
	}

	return &group, nil
}

// Rename возвращает группу и ID участников при изменении имени.
func (store *ConversationGroupStore) Rename(ctx context.Context, conversationID, currentUserID int64, name string) (*conversation.Group, []int64, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}

	if conversationID <= 0 || currentUserID <= 0 {
		return nil, nil, conversation.ErrNotFound
	}

	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, nil, fmt.Errorf("begin group rename transaction: %w", err)
	}
	defer tx.Rollback()

	repo := NewConversationRepository(tx)
	group, err := repo.lockGroupForOwner(ctx, conversationID, currentUserID)
	if err != nil {
		return nil, nil, err
	}

	if group.Name == name {
		return group, nil, nil
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE conversations_group SET name = $2 WHERE conversation_id = $1`, conversationID, name); err != nil {
		return nil, nil, fmt.Errorf("update group name: %w", err)
	}

	memberIDs, err := repo.listMemberIDs(ctx, conversationID)
	if err != nil {
		return nil, nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, nil, fmt.Errorf("commit group rename: %w", err)
	}

	group.Name = name

	return group, memberIDs, nil
}

func (store *ConversationGroupStore) TransferOwnership(ctx context.Context, conversationID, currentUserID, newOwnerUserID int64) (*conversation.Group, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if conversationID <= 0 || currentUserID <= 0 || newOwnerUserID <= 0 {
		return nil, conversation.ErrNotFound
	}

	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, fmt.Errorf("begin group ownership transfer: %w", err)
	}
	defer tx.Rollback()

	repo := NewConversationRepository(tx)
	group, err := repo.lockGroupForOwner(ctx, conversationID, currentUserID)
	if err != nil {
		return nil, err
	}

	if newOwnerUserID == currentUserID {
		return group, nil
	}

	err = tx.QueryRowContext(ctx, `
		UPDATE conversations_group g
		SET owner_user_id = $2
		WHERE g.conversation_id = $1
		  AND EXISTS (
			SELECT 1 FROM conversations_members m
			WHERE m.conversation_id = g.conversation_id
			  AND m.user_id = $2
		)
		RETURNING g.owner_user_id`, conversationID, newOwnerUserID).Scan(&group.OwnerUserID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, conversation.ErrNotFound
	}

	if err != nil {
		return nil, fmt.Errorf("update group owner: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO notifications (conversation_id, recipient_user_id, kind, created_at)
		VALUES ($1, $2, $3, $4)`,
		conversationID, group.OwnerUserID, notification.KindGroupTransferOwnership, time.Now().UTC()); err != nil {
		return nil, fmt.Errorf("create group ownership transfer notification: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit group ownership transfer: %w", err)
	}

	return group, nil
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
	if _, err := conversationRepository.lockGroupForOwner(ctx, conversationID, currentUserID); err != nil {
		return err
	}

	newInviteeUserIDs, err := conversationRepository.createGroupInvitations(ctx, conversationID, userIDs, createdAt)
	if err != nil {
		return err
	}
	if len(newInviteeUserIDs) > 0 {
		if err := conversationRepository.createGroupInvitationNotifications(ctx, conversationID, newInviteeUserIDs, createdAt); err != nil {
			return err
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit group invitations: %w", err)
	}

	return nil
}

// RespondToInvitation возвращает ID участников группы для уведомлений о новом вступлении.
func (store *ConversationGroupStore) RespondToInvitation(ctx context.Context, conversationID, currentUserID int64, response conversation.InvitationStatus) ([]int64, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if conversationID <= 0 || currentUserID <= 0 {
		return nil, conversation.ErrInvitationNotFound
	}

	if response != conversation.InvitationStatusAccepted && response != conversation.InvitationStatusDeclined {
		return nil, conversation.ErrInvalidInvitationResponse
	}

	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, fmt.Errorf("begin group invitation response transaction: %w", err)
	}
	defer tx.Rollback()

	conversationRepository := NewConversationRepository(tx)
	if err := conversationRepository.lockByID(ctx, conversationID); err != nil {
		if errors.Is(err, conversation.ErrNotFound) {
			return nil, conversation.ErrInvitationNotFound
		}
		return nil, err
	}

	updated, err := conversationRepository.updatePendingGroupInvitation(ctx, conversationID, currentUserID, response)
	if err != nil {
		return nil, err
	}

	if !updated {
		status, err := conversationRepository.getGroupInvitationStatus(ctx, conversationID, currentUserID)
		if err != nil {
			return nil, err
		}

		if status != response {
			return nil, conversation.ErrInvitationAlreadyAnswered
		}

		return nil, nil
	}

	var joined bool
	if response == conversation.InvitationStatusAccepted {
		joined, err = conversationRepository.addGroupMember(ctx, conversationID, currentUserID)
		if err != nil {
			return nil, err
		}
	}

	var memberIDs []int64
	if joined {
		if err := conversationRepository.createGroupSystemMessage(ctx, conversationID, currentUserID, conversation.MessageKindJoinedByInvitation, " вступил(а) в группу по персональному приглашению"); err != nil {
			return nil, err
		}

		memberIDs, err = conversationRepository.listMemberIDs(ctx, conversationID)
		if err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit group invitation response: %w", err)
	}

	return memberIDs, nil
}

// RemoveMember возвращает ID оставшихся участников, если записан самостоятельный выход.
func (store *ConversationGroupStore) RemoveMember(ctx context.Context, conversationID, currentUserID, memberUserID int64) ([]int64, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if conversationID <= 0 || currentUserID <= 0 || memberUserID <= 0 {
		return nil, conversation.ErrNotFound
	}

	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, fmt.Errorf("begin group member removal transaction: %w", err)
	}
	defer tx.Rollback()

	conversationRepository := NewConversationRepository(tx)
	if err := conversationRepository.lockByID(ctx, conversationID); err != nil {
		return nil, err
	}

	group, err := conversationRepository.GetGroupByIDForUser(ctx, conversationID, currentUserID)
	if err != nil {
		return nil, err
	}

	if currentUserID != memberUserID && group.OwnerUserID != currentUserID {
		return nil, conversation.ErrOwnerRequired
	}

	if group.OwnerUserID == memberUserID {
		return nil, conversation.ErrOwnerCannotLeave
	}

	if err := conversationRepository.removeMember(ctx, conversationID, memberUserID); err != nil {
		return nil, err
	}

	var remainingMemberIDs []int64
	if currentUserID == memberUserID {
		if err := conversationRepository.createGroupSystemMessage(ctx, conversationID, memberUserID,
			conversation.MessageKindLeftGroup, " вышел(а) из группы"); err != nil {
			return nil, err
		}

		remainingMemberIDs, err = conversationRepository.listMemberIDs(ctx, conversationID)
		if err != nil {
			return nil, err
		}
	} else {
		var removedUsername string
		if err := tx.QueryRowContext(ctx, "SELECT username FROM users WHERE id = $1", memberUserID).Scan(&removedUsername); err != nil {
			return nil, fmt.Errorf("read removed group member's username: %w", err)
		}

		if err := conversationRepository.createGroupSystemMessage(ctx, conversationID, currentUserID,
			conversation.MessageKindRemovedFromGroup, " исключил(а) "+removedUsername+" из группы"); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit group member removal: %w", err)
	}

	return remainingMemberIDs, nil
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
	if _, err := conversationRepository.lockGroupForOwner(ctx, conversationID, currentUserID); err != nil {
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

// JoinByInvite возвращает группу и ID участников для уведомления о новом вступлении.
// При повторном переходе список ID пуст.
func (store *ConversationGroupStore) JoinByInvite(ctx context.Context, currentUserID int64, tokenHash []byte) (*conversation.Group, []int64, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}

	if currentUserID <= 0 || len(tokenHash) != sha256.Size {
		return nil, nil, conversation.ErrNotFound
	}

	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, nil, fmt.Errorf("begin group join transaction: %w", err)
	}
	defer tx.Rollback()

	conversationRepository := NewConversationRepository(tx)
	conversationID, err := conversationRepository.lockGroupByInvite(ctx, tokenHash)
	if err != nil {
		return nil, nil, err
	}

	// Ссылка могла измениться, пока транзакция ждала блокировку переписки.
	group, err := conversationRepository.getGroupByInvite(ctx, conversationID, tokenHash)
	if err != nil {
		return nil, nil, err
	}

	joined, err := conversationRepository.addGroupMember(ctx, conversationID, currentUserID)
	if err != nil {
		return nil, nil, err
	}

	if _, err := conversationRepository.updatePendingGroupInvitation(ctx, conversationID, currentUserID, conversation.InvitationStatusAccepted); err != nil {
		return nil, nil, err
	}

	var memberIDs []int64
	if joined {
		if err := conversationRepository.createGroupSystemMessage(ctx, conversationID, currentUserID,
			conversation.MessageKindJoinedByLink, " вступил(а) в группу по ссылке-приглашению"); err != nil {
			return nil, nil, err
		}

		memberIDs, err = conversationRepository.listMemberIDs(ctx, conversationID)
		if err != nil {
			return nil, nil, err
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, nil, fmt.Errorf("commit group join: %w", err)
	}

	return group, memberIDs, nil
}

func (repo *ConversationRepository) createGroupSystemMessage(ctx context.Context, conversationID, userID int64, kind conversation.MessageKind, textSuffix string) error {
	var username string
	if err := repo.db.QueryRowContext(ctx, "SELECT username FROM users WHERE id = $1", userID).Scan(&username); err != nil {
		return fmt.Errorf("read username for group system message: %w", err)
	}

	message := &conversation.Message{
		ConversationID: conversationID,
		SenderUserID:   userID,
		Kind:           kind,
		Text:           username + textSuffix,
		CreatedAt:      time.Now().UTC(),
	}

	return NewConversationMessageRepository(repo.db).Create(ctx, message)
}

// addGroupMember вызывается в транзакции под блокировкой переписки.
func (repo *ConversationRepository) addGroupMember(ctx context.Context, conversationID, userID int64) (bool, error) {
	result, err := repo.db.ExecContext(ctx, `
		INSERT INTO conversations_members (conversation_id, user_id)
		VALUES ($1, $2)
		ON CONFLICT (conversation_id, user_id) DO NOTHING`, conversationID, userID)
	if err != nil {
		return false, fmt.Errorf("add group member: %w", err)
	}

	inserted, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("count inserted group members: %w", err)
	}

	if inserted == 0 {
		return false, nil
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
