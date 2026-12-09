package repository

import (
	"context"
	"fmt"
	"time"

	"chat/internal/model/conversation"
)

func (repo *ConversationRepository) ListPendingGroupInvitations(ctx context.Context, currentUserID int64) ([]conversation.GroupInvitation, error) {
	rows, err := repo.db.QueryContext(ctx, `
		SELECT i.conversation_id, g.name, i.created_at
		FROM conversations_group_invitations i
			JOIN conversations_group g ON g.conversation_id = i.conversation_id
		WHERE i.user_id = $1
		  AND i.status = 'pending'
		ORDER BY i.created_at DESC, i.conversation_id DESC`, currentUserID)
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

func (repo *ConversationRepository) createGroupInvitations(ctx context.Context, conversationID int64, userIDs []int64, createdAt time.Time) error {
	_, err := repo.db.ExecContext(ctx, `
		INSERT INTO conversations_group_invitations (conversation_id, user_id, created_at)
		SELECT $1, invitee.user_id, $3::timestamptz
		FROM unnest($2::bigint[]) AS invitee(user_id)
		WHERE NOT EXISTS (
			SELECT 1 FROM conversations_members m
			WHERE m.conversation_id = $1
			  AND m.user_id = invitee.user_id
		)
		ON CONFLICT (conversation_id, user_id) DO NOTHING`, conversationID, userIDs, createdAt)
	if err != nil {
		return fmt.Errorf("create group invitations: %w", err)
	}

	return nil
}
