package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"chat/internal/model/notification"
	"chat/internal/model/taskqueue"
)

const taskKindNotifyUserMention = "notify_user_mention"

type TaskQueueRepository struct {
	tx *sql.Tx
}

func NewTaskQueueRepository(tx *sql.Tx) *TaskQueueRepository {
	return &TaskQueueRepository{tx: tx}
}

// LockNextUserMention блокирует готовую задачу до конца транзакции.
// Если доступных задач нет, возвращает nil.
func (repo *TaskQueueRepository) LockNextUserMention(ctx context.Context, now time.Time) (*taskqueue.UserMentionTask, error) {
	var task taskqueue.UserMentionTask

	err := repo.tx.QueryRowContext(ctx, `
		SELECT task_queue.id,
		       task_queue_user_mentions.conversation_message_id,
		       task_queue_user_mentions.recipient_user_id,
		       task_queue.attempts
		FROM task_queue
			JOIN task_queue_user_mentions ON task_queue_user_mentions.task_id = task_queue.id
		WHERE task_queue.kind = $1
		  AND task_queue.available_at <= $2
		  AND task_queue.failed_at IS NULL
		ORDER BY task_queue.available_at, task_queue.id
		LIMIT 1
		FOR UPDATE OF task_queue SKIP LOCKED`, taskKindNotifyUserMention, now).
		Scan(&task.ID, &task.ConversationMessageID, &task.RecipientUserID, &task.Attempts)

	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("lock next mention task: %w", err)
	}

	return &task, nil
}

// CompleteUserMention удаляет заблокированную задачу и сообщает, создано ли уведомление.
func (repo *TaskQueueRepository) CompleteUserMention(ctx context.Context, taskID int64) (bool, error) {
	// Предикат ON CONFLICT совпадает с условием частичного индекса notifications_user_mention_unique.
	result, err := repo.tx.ExecContext(ctx, `
		INSERT INTO notifications (conversation_id, recipient_user_id, kind, conversation_message_id, created_at)
		SELECT conversations_messages.conversation_id, task_queue_user_mentions.recipient_user_id,
		       $3::text, conversations_messages.id, conversations_messages.created_at
		FROM task_queue
			JOIN task_queue_user_mentions ON task_queue_user_mentions.task_id = task_queue.id
			JOIN conversations_messages ON conversations_messages.id = task_queue_user_mentions.conversation_message_id
		WHERE task_queue.id = $1
		  AND task_queue.kind = $2
		  AND conversations_messages.deleted_at IS NULL
		ON CONFLICT (conversation_message_id, recipient_user_id)
		WHERE kind = 'user_mention' DO NOTHING`, taskID, taskKindNotifyUserMention, notification.KindUserMention)

	if err != nil {
		return false, fmt.Errorf("create queued mention notification: %w", err)
	}

	created, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("count created mention notifications: %w", err)
	}

	if _, err := repo.tx.ExecContext(ctx, `
		DELETE FROM task_queue
		USING task_queue_user_mentions
		WHERE task_queue.id = $1
		  AND task_queue.kind = $2
		  AND task_queue_user_mentions.task_id = task_queue.id`, taskID, taskKindNotifyUserMention); err != nil {
		return false, fmt.Errorf("delete completed mention task: %w", err)
	}

	return created > 0, nil
}

func (repo *TaskQueueRepository) deleteUserMentionTasks(ctx context.Context, messageID int64, retainedUsernames []string) error {
	if _, err := repo.tx.ExecContext(ctx, `
		DELETE FROM task_queue
		USING task_queue_user_mentions
		WHERE task_queue.id = task_queue_user_mentions.task_id
		  AND task_queue.kind = $1
		  AND task_queue_user_mentions.conversation_message_id = $2
		  AND NOT EXISTS (
		      SELECT 1 FROM users recipient
		      WHERE recipient.id = task_queue_user_mentions.recipient_user_id
		        AND recipient.username = ANY($3::text[])
		  )`, taskKindNotifyUserMention, messageID, retainedUsernames); err != nil {
		return fmt.Errorf("delete message mention tasks: %w", err)
	}
	return nil
}

// ScheduleRetry записывает ошибку заблокированной задачи и назначает время следующей попытки.
func (repo *TaskQueueRepository) ScheduleRetry(ctx context.Context, taskID int64, availableAt time.Time, lastError string) error {
	if _, err := repo.tx.ExecContext(ctx, `
		UPDATE task_queue
		SET attempts = attempts + 1,
		    last_error = $3,
		    available_at = $2
		WHERE id = $1
		  AND failed_at IS NULL`, taskID, availableAt, lastError); err != nil {
		return fmt.Errorf("schedule task retry: %w", err)
	}

	return nil
}

// MarkFailed отмечает окончательный сбой заблокированной задачи.
func (repo *TaskQueueRepository) MarkFailed(ctx context.Context, taskID int64, failedAt time.Time, lastError string) error {
	if _, err := repo.tx.ExecContext(ctx, `
		UPDATE task_queue
		SET attempts = attempts + 1,
		    last_error = $3,
		    failed_at = $2
		WHERE id = $1
		  AND failed_at IS NULL`, taskID, failedAt, lastError); err != nil {
		return fmt.Errorf("mark task failed: %w", err)
	}

	return nil
}

// EnqueueUserMentions ставит задачи в транзакции вызывающего кода.
func (repo *TaskQueueRepository) EnqueueUserMentions(ctx context.Context, conversationID, messageID int64, usernames []string) error {
	if len(usernames) == 0 {
		return nil
	}

	recipientUserIDs, err := repo.listMentionRecipientUserIDs(ctx, conversationID, messageID, usernames)
	if err != nil {
		return err
	}

	for _, recipientUserID := range recipientUserIDs {
		if err := repo.enqueueUserMention(ctx, messageID, recipientUserID); err != nil {
			return err
		}
	}

	return nil
}

func (repo *TaskQueueRepository) listMentionRecipientUserIDs(ctx context.Context, conversationID, messageID int64, usernames []string) ([]int64, error) {
	// Литерал n.kind позволяет использовать notifications_user_mention_unique в общем плане.
	rows, err := repo.tx.QueryContext(ctx, `
		SELECT group_member.user_id
		FROM conversations_messages original_message
			JOIN conversations_group g ON g.conversation_id = original_message.conversation_id
			JOIN conversations_members group_member ON group_member.conversation_id = original_message.conversation_id
			JOIN users recipient ON recipient.id = group_member.user_id
		WHERE original_message.conversation_id = $1
		  AND original_message.id = $2
		  AND original_message.deleted_at IS NULL
		  AND group_member.user_id <> original_message.sender_user_id
		  AND recipient.username = ANY($3::text[])
		  AND NOT EXISTS (
			  SELECT 1
			  FROM task_queue_user_mentions m
			  WHERE m.conversation_message_id = original_message.id
			    AND m.recipient_user_id = group_member.user_id
		  )
		  AND NOT EXISTS (
			  SELECT 1
			  FROM notifications n
			  WHERE n.conversation_message_id = original_message.id
			    AND n.recipient_user_id = group_member.user_id
			    AND n.kind = 'user_mention'
		  )
		ORDER BY group_member.user_id`, conversationID, messageID, usernames)

	if err != nil {
		return nil, fmt.Errorf("list mention recipients: %w", err)
	}
	defer rows.Close()

	var recipientUserIDs []int64
	for rows.Next() {
		var userID int64
		if err := rows.Scan(&userID); err != nil {
			return nil, fmt.Errorf("scan mention recipient: %w", err)
		}
		recipientUserIDs = append(recipientUserIDs, userID)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read mention recipients: %w", err)
	}

	return recipientUserIDs, nil
}

func (repo *TaskQueueRepository) enqueueUserMention(ctx context.Context, messageID, recipientUserID int64) error {
	var taskID int64

	if err := repo.tx.QueryRowContext(ctx, `
		INSERT INTO task_queue (kind) VALUES ($1) RETURNING id`, taskKindNotifyUserMention).Scan(&taskID); err != nil {
		return fmt.Errorf("create mention task: %w", err)
	}

	var storedTaskID int64

	err := repo.tx.QueryRowContext(ctx, `
		INSERT INTO task_queue_user_mentions (task_id, conversation_message_id, recipient_user_id)
		VALUES ($1, $2, $3)
		ON CONFLICT (conversation_message_id, recipient_user_id) DO NOTHING
		RETURNING task_id`, taskID, messageID, recipientUserID).Scan(&storedTaskID)

	if errors.Is(err, sql.ErrNoRows) {
		// Параллельный вызов успел поставить задачу для этой пары. Удаляем свою строку без данных.
		if _, err := repo.tx.ExecContext(ctx, "DELETE FROM task_queue WHERE id = $1", taskID); err != nil {
			return fmt.Errorf("delete duplicate mention task: %w", err)
		}
		return nil
	}

	if err != nil {
		return fmt.Errorf("store mention task details: %w", err)
	}

	return nil
}
