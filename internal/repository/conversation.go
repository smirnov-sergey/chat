package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"chat/internal/model/conversation"
)

type conversationQueryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

type ConversationRepository struct {
	db conversationQueryer
}

func NewConversationRepository(db conversationQueryer) *ConversationRepository {
	return &ConversationRepository{db: db}
}

func (repo *ConversationRepository) lockByID(ctx context.Context, conversationID int64) error {
	var id int64

	err := repo.db.QueryRowContext(ctx, `SELECT id  FROM conversations WHERE id = $1 FOR NO KEY UPDATE`, conversationID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return conversation.ErrNotFound
	}

	if err != nil {
		return fmt.Errorf("lock conversation: %w", err)
	}

	return nil
}

func (repo *ConversationRepository) lockGroupForOwner(ctx context.Context, conversationID, currentUserID int64) (*conversation.Group, error) {
	if err := repo.lockByID(ctx, conversationID); err != nil {
		return nil, err
	}

	group, err := repo.GetGroupByIDForUser(ctx, conversationID, currentUserID)
	if err != nil {
		return nil, err
	}

	if group.OwnerUserID != currentUserID {
		return nil, conversation.ErrOwnerRequired
	}

	return group, nil
}

func (repo *ConversationRepository) Create(ctx context.Context, c *conversation.Conversation) error {
	var id int64
	var createdAt time.Time

	err := repo.db.QueryRowContext(ctx, `
		INSERT INTO conversations (type, created_at)
		VALUES ($1, $2)
		RETURNING id, created_at`,
		c.Type,
		c.CreatedAt,
	).Scan(&id, &createdAt)

	if err != nil {
		return fmt.Errorf("create conversation: %w", err)
	}

	c.ID = id
	c.CreatedAt = createdAt

	return nil
}

func (repo *ConversationRepository) GetDirectByUsers(ctx context.Context, firstUserID, secondUserID int64) (*conversation.Conversation, error) {
	lowUserID := min(firstUserID, secondUserID)
	highUserID := max(firstUserID, secondUserID)

	row := repo.db.QueryRowContext(ctx, `
		SELECT c.id, c.type, c.created_at
		FROM conversations c
			JOIN conversations_direct d ON d.conversation_id = c.id
		WHERE d.low_user_id = $1 AND d.high_user_id = $2`,
		lowUserID,
		highUserID,
	)
	c, err := scanConversation(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, conversation.ErrNotFound
	}

	if err != nil {
		return nil, fmt.Errorf("get direct conversation by users: %w", err)
	}

	return c, nil
}

func (repo *ConversationRepository) GetPersonalByUser(ctx context.Context, userID int64) (*conversation.Conversation, error) {
	row := repo.db.QueryRowContext(ctx, `
		SELECT c.id, c.type, c.created_at
		FROM conversations c
			JOIN conversations_personal p ON p.conversation_id = c.id
		WHERE p.user_id = $1`,
		userID,
	)
	c, err := scanConversation(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, conversation.ErrNotFound
	}

	if err != nil {
		return nil, fmt.Errorf("get personal conversation by user: %w", err)
	}

	return c, nil
}

func (repo *ConversationRepository) GetByIDForUser(ctx context.Context, conversationID, currentUserID int64) (*conversation.Conversation, error) {
	row := repo.db.QueryRowContext(ctx, `
		SELECT c.id, c.type, c.created_at
		FROM conversations c
			JOIN conversations_members m ON m.conversation_id = c.id
		WHERE c.id = $1 AND m.user_id = $2`,
		conversationID,
		currentUserID,
	)

	c, err := scanConversation(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, conversation.ErrNotFound
	}

	if err != nil {
		return nil, fmt.Errorf("get conversation by ID for user: %w", err)
	}

	return c, nil
}

func (repo *ConversationRepository) GetGroupByIDForUser(ctx context.Context, conversationID, currentUserID int64) (*conversation.Group, error) {
	row := repo.db.QueryRowContext(ctx, `
		SELECT c.id, c.type, c.created_at, g.owner_user_id, g.name
		FROM conversations c
			JOIN conversations_group g ON g.conversation_id = c.id
			JOIN conversations_members m ON m.conversation_id = c.id
		WHERE c.id = $1
		  AND m.user_id = $2`, conversationID, currentUserID)

	group, err := scanGroup(row)

	if errors.Is(err, sql.ErrNoRows) {
		return nil, conversation.ErrNotFound
	}

	if err != nil {
		return nil, fmt.Errorf("get group conversation by ID for user: %w", err)
	}

	return group, nil
}

func (repo *ConversationRepository) ListGroupMembersForOwner(ctx context.Context, conversationID, ownerID int64) ([]conversation.GroupMember, error) {
	rows, err := repo.db.QueryContext(ctx, `
		SELECT u.id, u.username
		FROM conversations_group g
			JOIN conversations_members m ON m.conversation_id = g.conversation_id
			JOIN users u ON u.id = m.user_id
		WHERE g.conversation_id = $1
		  AND g.owner_user_id = $2
		ORDER BY u.username`, conversationID, ownerID)
	if err != nil {
		return nil, fmt.Errorf("list group members: %w", err)
	}
	defer rows.Close()

	var members []conversation.GroupMember
	for rows.Next() {
		var member conversation.GroupMember
		if err := rows.Scan(&member.UserID, &member.Username); err != nil {
			return nil, fmt.Errorf("scan group member: %w", err)
		}
		members = append(members, member)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read group members: %w", err)
	}

	if len(members) == 0 {
		return nil, conversation.ErrNotFound
	}

	return members, nil
}

const conversationListPageSize = 50

const conversationListQuery = `
		SELECT c.id,
			   c.type,
			   c.created_at,
			   CASE c.type
				   WHEN $3 THEN 'Избранное'
				   WHEN $4 THEN u.name
				   WHEN $5 THEN g.name
				   END AS title,
			   last_message.id,
			   last_message.sender_user_id,
			   last_message.client_message_id::text,
			   last_message.kind,
			   last_message.text,
			   last_message.created_at,
			   last_message.edited_at,
			   last_message.original_text_hash,
			   first_unread.id,
			   peer.last_read_message_id,
			   group_read.max_read_message_id,
			   f.id, f.conversation_message_id, f.storage_key::text, f.filename, f.size, f.mime_type, f.file_sha256, f.metadata
		FROM conversations c
			JOIN conversations_members m ON m.conversation_id = c.id
			LEFT JOIN conversations_direct d ON d.conversation_id = c.id AND c.type = $4
			LEFT JOIN users u ON u.id = CASE
				WHEN d.low_user_id = $1 THEN d.high_user_id
				ELSE d.low_user_id
			END
			LEFT JOIN conversations_members peer ON peer.conversation_id = d.conversation_id AND peer.user_id = u.id
			LEFT JOIN conversations_group g ON g.conversation_id = c.id AND c.type = $5
			LEFT JOIN LATERAL (
				SELECT MAX(other_member.last_read_message_id) AS max_read_message_id
				FROM conversations_members other_member
				WHERE c.type = $5
				  AND other_member.conversation_id = c.id
				  AND other_member.user_id <> m.user_id
			) group_read ON true
			LEFT JOIN LATERAL (
				SELECT cm.id, cm.sender_user_id, cm.client_message_id, cm.kind, cm.text, cm.created_at, cm.edited_at, cm.original_text_hash
				FROM conversations_messages cm
				WHERE cm.conversation_id = c.id
				  AND cm.deleted_at IS NULL
				  AND NOT EXISTS (
				      SELECT 1 FROM conversations_messages_deletions deletion
				      WHERE deletion.conversation_message_id = cm.id
				        AND deletion.user_id = m.user_id
				  )
				ORDER BY cm.id DESC
				LIMIT 1
			) last_message ON true
			LEFT JOIN conversations_messages_files f ON f.conversation_message_id = last_message.id AND last_message.kind = $2
			LEFT JOIN LATERAL (
				SELECT cm.id
				FROM conversations_messages cm
				WHERE c.type <> $3
				  AND cm.conversation_id = c.id
				  AND cm.id > COALESCE(m.last_read_message_id, 0)
				  AND cm.sender_user_id <> m.user_id
				  AND cm.kind = $2
				  AND cm.deleted_at IS NULL
				  AND NOT EXISTS (
				      SELECT 1 FROM conversations_messages_deletions deletion
				      WHERE deletion.conversation_message_id = cm.id
				        AND deletion.user_id = m.user_id
				  )
				ORDER BY cm.id
				LIMIT 1
			) first_unread ON true
		WHERE m.user_id = $1`

const conversationListOrder = " ORDER BY COALESCE(last_message.created_at, c.created_at) DESC, c.id DESC"

func (repo *ConversationRepository) ListByUser(ctx context.Context, currentUserID int64) ([]conversation.ListItem, error) {
	return repo.listByUser(ctx, currentUserID, conversationListQuery+conversationListOrder)
}

func (repo *ConversationRepository) ListPageByUser(ctx context.Context, currentUserID int64, before *conversation.ListCursor) (*conversation.ListPage, error) {
	var items []conversation.ListItem
	var err error

	if before != nil {
		query := conversationListQuery + " AND (COALESCE(last_message.created_at, c.created_at), c.id) < ($6, $7)" + conversationListOrder + " LIMIT $8"
		items, err = repo.listByUser(ctx, currentUserID, query, before.ActivityAt, before.ID, conversationListPageSize+1)
	} else {
		query := conversationListQuery + conversationListOrder + " LIMIT $6"
		items, err = repo.listByUser(ctx, currentUserID, query, conversationListPageSize+1)
	}

	if err != nil {
		return nil, err
	}

	page := &conversation.ListPage{Conversations: items}
	if len(items) > conversationListPageSize {
		page.Conversations = items[:conversationListPageSize]
		cursor := page.Conversations[len(page.Conversations)-1].Cursor()
		page.NextCursor = &cursor
	}

	return page, nil
}

func (repo *ConversationRepository) listByUser(ctx context.Context, currentUserID int64, query string, args ...any) ([]conversation.ListItem, error) {
	bindParams := []any{
		currentUserID,
		conversation.MessageKindSent,
		conversation.TypePersonal,
		conversation.TypeDirect,
		conversation.TypeGroup,
	}

	bindParams = append(bindParams, args...)
	rows, err := repo.db.QueryContext(ctx, query, bindParams...)
	if err != nil {
		return nil, fmt.Errorf("list user conversations: %w", err)
	}
	defer rows.Close()

	conversations := make([]conversation.ListItem, 0)
	for rows.Next() {
		var c conversation.ListItem
		var messageID, senderUserID sql.NullInt64
		var clientMessageID *string
		var messageKind, messageText sql.NullString
		var messageCreatedAt sql.NullTime
		var messageEditedAt *time.Time
		var originalTextHash []byte

		file, err := scanMessageFile(rows,
			&c.ID, &c.Type, &c.CreatedAt, &c.Title,
			&messageID, &senderUserID, &clientMessageID, &messageKind, &messageText, &messageCreatedAt, &messageEditedAt, &originalTextHash,
			&c.FirstUnreadMessageID, &c.PeerLastReadMessageID, &c.GroupMaxReadMessageID,
		)
		if err != nil {
			return nil, fmt.Errorf("scan user conversation: %w", err)
		}
		c.HasUnread = c.FirstUnreadMessageID != nil

		if messageID.Valid {
			c.LastMessage = &conversation.Message{
				ID:               messageID.Int64,
				ConversationID:   c.ID,
				SenderUserID:     senderUserID.Int64,
				ClientMessageID:  clientMessageID,
				Kind:             conversation.MessageKind(messageKind.String),
				Text:             messageText.String,
				CreatedAt:        messageCreatedAt.Time,
				EditedAt:         messageEditedAt,
				OriginalTextHash: originalTextHash,
				File:             file,
			}
		}
		conversations = append(conversations, c)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read user conversations: %w", err)
	}

	return conversations, nil
}

func (repo *ConversationRepository) createDirect(ctx context.Context, conversationID, lowUserID, highUserID int64) error {
	result, err := repo.db.ExecContext(ctx, `
		INSERT INTO conversations_direct (conversation_id, low_user_id, high_user_id)
		VALUES ($1, $2, $3)
		ON CONFLICT (low_user_id, high_user_id) DO NOTHING`,
		conversationID,
		lowUserID,
		highUserID,
	)
	if err != nil {
		return fmt.Errorf("create direct conversation pair: %w", err)
	}

	count, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("count inserted direct conversation pairs: %w", err)
	}

	if count == 0 {
		return conversation.ErrAlreadyExists
	}

	return nil
}

func (repo *ConversationRepository) createPersonal(ctx context.Context, conversationID, userID int64) error {
	result, err := repo.db.ExecContext(ctx, `
		INSERT INTO conversations_personal (conversation_id, user_id)
		VALUES ($1, $2)
		ON CONFLICT (user_id) DO NOTHING`,
		conversationID,
		userID,
	)
	if err != nil {
		return fmt.Errorf("create personal conversation owner: %w", err)
	}

	count, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("count inserted personal conversation owners: %w", err)
	}

	if count == 0 {
		return conversation.ErrAlreadyExists
	}

	return nil
}

func (repo *ConversationRepository) createGroup(ctx context.Context, group *conversation.Group) error {
	_, err := repo.db.ExecContext(ctx, `
		INSERT INTO conversations_group (conversation_id, owner_user_id, name)
		VALUES ($1, $2, $3)`, group.ID, group.OwnerUserID, group.Name)

	if err != nil {
		return fmt.Errorf("create group conversation details: %w", err)
	}

	return nil
}

func (repo *ConversationRepository) setGroupInviteTokenHash(ctx context.Context, conversationID int64, tokenHash []byte) error {
	_, err := repo.db.ExecContext(ctx, `
		UPDATE conversations_group SET invite_token_hash = $2 WHERE conversation_id = $1`,
		conversationID, tokenHash,
	)
	if err != nil {
		return fmt.Errorf("set group invite token hash: %w", err)
	}

	return nil
}

func (repo *ConversationRepository) lockGroupByInvite(ctx context.Context, tokenHash []byte) (int64, error) {
	var conversationID int64

	err := repo.db.QueryRowContext(ctx, `
		SELECT c.id
		FROM conversations c
			JOIN conversations_group g ON g.conversation_id = c.id
		WHERE g.invite_token_hash = $1
		FOR NO KEY UPDATE OF c`, tokenHash).Scan(&conversationID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, conversation.ErrNotFound
	}

	if err != nil {
		return 0, fmt.Errorf("lock group by invite: %w", err)
	}

	return conversationID, nil
}

func (repo *ConversationRepository) getGroupByInvite(ctx context.Context, conversationID int64, tokenHash []byte) (*conversation.Group, error) {
	row := repo.db.QueryRowContext(ctx, `
		SELECT c.id, c.type, c.created_at, g.owner_user_id, g.name
		FROM conversations c
			JOIN conversations_group g ON g.conversation_id = c.id
		WHERE c.id = $1
		  AND g.invite_token_hash = $2`,
		conversationID, tokenHash)

	group, err := scanGroup(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, conversation.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get group by invite: %w", err)
	}

	return group, nil
}

func (repo *ConversationRepository) createMembers(ctx context.Context, conversationID int64, userIDs []int64) error {
	for _, userID := range userIDs {
		_, err := repo.db.ExecContext(ctx, `
			INSERT INTO conversations_members (conversation_id, user_id)
			VALUES ($1, $2)`,
			conversationID,
			userID,
		)

		if err != nil {
			return fmt.Errorf("create conversation member: %w", err)
		}
	}

	return nil
}

func scanConversation(row *sql.Row) (*conversation.Conversation, error) {
	var c conversation.Conversation
	if err := row.Scan(&c.ID, &c.Type, &c.CreatedAt); err != nil {
		return nil, err
	}

	return &c, nil
}

func scanGroup(row *sql.Row) (*conversation.Group, error) {
	var group conversation.Group
	if err := row.Scan(&group.ID, &group.Type, &group.CreatedAt, &group.OwnerUserID, &group.Name); err != nil {
		return nil, err
	}
	return &group, nil
}

func (repo *ConversationRepository) removeMember(ctx context.Context, conversationID, userID int64) error {
	result, err := repo.db.ExecContext(ctx, `
		DELETE FROM conversations_members
		WHERE conversation_id = $1 AND user_id = $2
	`, conversationID, userID)
	if err != nil {
		return fmt.Errorf("remove conversation member: %w", err)
	}

	count, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("count removed conversation members: %w", err)
	}
	if count == 0 {
		return conversation.ErrNotFound
	}

	return nil
}

func (repo *ConversationRepository) countMembers(ctx context.Context, conversationID int64) (int, error) {
	var count int

	if err := repo.db.QueryRowContext(ctx, "SELECT count(*) FROM conversations_members WHERE conversation_id = $1", conversationID).Scan(&count); err != nil {
		return 0, fmt.Errorf("count conversation members: %w", err)
	}

	return count, nil
}

func (repo *ConversationRepository) listMemberIDs(ctx context.Context, conversationID int64) ([]int64, error) {
	rows, err := repo.db.QueryContext(ctx, `
		SELECT user_id
		FROM conversations_members
		WHERE conversation_id = $1
		ORDER BY user_id`, conversationID)
	if err != nil {
		return nil, fmt.Errorf("list conversation members: %w", err)
	}

	userIDs, err := scanMemberIDs(rows)
	if err != nil {
		return nil, fmt.Errorf("list conversation members: %w", err)
	}

	return userIDs, nil
}

func scanMemberIDs(rows *sql.Rows) ([]int64, error) {
	defer rows.Close()

	var userIDs []int64
	for rows.Next() {
		var userID int64
		if err := rows.Scan(&userID); err != nil {
			return nil, fmt.Errorf("scan conversation member ID: %w", err)
		}
		userIDs = append(userIDs, userID)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return userIDs, nil
}
