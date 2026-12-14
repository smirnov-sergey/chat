package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"chat/internal/model/conversation"
	"chat/internal/model/notification"
)

func (repo *ConversationRepository) ListPendingGroupInvitations(ctx context.Context, currentUserID int64) ([]conversation.GroupInvitation, error) {
	rows, err := repo.db.QueryContext(ctx, `
		SELECT i.conversation_id, g.name, i.created_at
		FROM conversations_group_invitations i
			JOIN conversations_group g ON g.conversation_id = i.conversation_id
		WHERE i.user_id = $1
		  AND i.status = $2
		ORDER BY i.created_at DESC, i.conversation_id DESC`, currentUserID, conversation.InvitationStatusPending)
	if err != nil {
		return nil, fmt.Errorf("list pending group invitations: %w", err)
	}
	defer rows.Close()

	invitations := make([]conversation.GroupInvitation, 0)
	for rows.Next() {
		var invitation conversation.GroupInvitation
		if err := rows.Scan(&invitation.ConversationID, &invitation.GroupName, &invitation.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan group invitation: %w", err)
		}
		invitations = append(invitations, invitation)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read pending group invitations: %w", err)
	}

	return invitations, nil
}

func (repo *ConversationRepository) createGroupInvitations(ctx context.Context, conversationID int64, userIDs []int64, createdAt time.Time) ([]int64, error) {
	if len(userIDs) == 0 {
		return nil, nil
	}

	rows, err := repo.db.QueryContext(ctx, `
		INSERT INTO conversations_group_invitations (conversation_id, user_id, created_at)
		SELECT $1, invitee.user_id, $3::timestamptz
		FROM unnest($2::bigint[]) AS invitee(user_id)
		WHERE NOT EXISTS (
			SELECT 1 FROM conversations_members m
			WHERE m.conversation_id = $1
			  AND m.user_id = invitee.user_id
		)
		ON CONFLICT (conversation_id, user_id) DO NOTHING
		RETURNING user_id`, conversationID, userIDs, createdAt)
	if err != nil {
		return nil, fmt.Errorf("create group invitations: %w", err)
	}
	defer rows.Close()

	var newInviteeUserIDs []int64

	for rows.Next() {
		var userID int64

		if err := rows.Scan(&userID); err != nil {
			return nil, fmt.Errorf("scan new invitee ID: %w", err)
		}

		newInviteeUserIDs = append(newInviteeUserIDs, userID)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read new invitee IDs: %w", err)
	}

	return newInviteeUserIDs, nil
}

func (repo *ConversationRepository) createGroupInvitationNotifications(ctx context.Context, conversationID int64, recipientUserIDs []int64, createdAt time.Time) error {
	_, err := repo.db.ExecContext(ctx, `
		INSERT INTO notifications (conversation_id, recipient_user_id, kind, created_at)
		SELECT $1, recipient.user_id, $3::text, $4::timestamptz
		FROM unnest($2::bigint[]) AS recipient(user_id)`,
		conversationID, recipientUserIDs, notification.KindGroupInvitation, createdAt)
	if err != nil {
		return fmt.Errorf("create group invitation notifications: %w", err)
	}

	return nil
}

func (repo *ConversationRepository) updatePendingGroupInvitation(ctx context.Context, conversationID, currentUserID int64, status conversation.InvitationStatus) (bool, error) {
	result, err := repo.db.ExecContext(ctx, `
		UPDATE conversations_group_invitations
		SET status = $3
		WHERE conversation_id = $1
		  AND user_id = $2
		  AND status = $4`,
		conversationID, currentUserID, status, conversation.InvitationStatusPending)
	if err != nil {
		return false, fmt.Errorf("update pending group invitation: %w", err)
	}

	count, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("count updated group invitations: %w", err)
	}

	return count > 0, nil
}

func (repo *ConversationRepository) getGroupInvitationStatus(ctx context.Context, conversationID, currentUserID int64) (conversation.InvitationStatus, error) {
	var status conversation.InvitationStatus

	err := repo.db.QueryRowContext(ctx, `
		SELECT status
		FROM conversations_group_invitations
		WHERE conversation_id = $1
		  AND user_id = $2`, conversationID, currentUserID).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return "", conversation.ErrInvitationNotFound
	}

	if err != nil {
		return "", fmt.Errorf("get group invitation status: %w", err)
	}

	return status, nil
}
