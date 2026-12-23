package worker

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"chat/internal/model/taskqueue"
	"chat/internal/repository"
)

const userMentionPollInterval = time.Second

type UserMentionNotifier interface {
	NotifyLists(userIDs []int64)
}

type UserMentionWorker struct {
	db       *sql.DB
	logger   *slog.Logger
	notifier UserMentionNotifier
}

func NewUserMentionWorker(db *sql.DB, logger *slog.Logger, notifier UserMentionNotifier) *UserMentionWorker {
	return &UserMentionWorker{db: db, logger: logger, notifier: notifier}
}

// Run обрабатывает готовые задачи до отмены контекста.
func (worker *UserMentionWorker) Run(ctx context.Context) {
	ticker := time.NewTicker(userMentionPollInterval)
	defer ticker.Stop()

	for ctx.Err() == nil {
		processed, err := worker.ProcessNext(ctx)
		if err != nil && ctx.Err() == nil {
			worker.logger.ErrorContext(ctx, "process user mention task", "error", err)
		}

		if processed {
			continue
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// ProcessNext обрабатывает одну готовую задачу. Если доступных задач нет, возвращает false, nil.
func (worker *UserMentionWorker) ProcessNext(ctx context.Context) (bool, error) {
	tx, err := worker.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return false, fmt.Errorf("begin mention task transaction: %w", err)
	}
	defer tx.Rollback()

	queue := repository.NewTaskQueueRepository(tx)
	task, err := queue.LockNextUserMention(ctx, time.Now().UTC())
	if err != nil || task == nil {
		return false, err
	}

	if _, err := tx.ExecContext(ctx, "SAVEPOINT complete_user_mention"); err != nil {
		return false, fmt.Errorf("create mention task savepoint: %w", err)
	}

	created, completionErr := queue.CompleteUserMention(ctx, task.ID)
	if completionErr != nil {
		if _, err := tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT complete_user_mention"); err != nil {
			return false, errors.Join(completionErr, fmt.Errorf("rollback mention task completion: %w", err))
		}

		if err := recordUserMentionFailure(ctx, queue, *task, time.Now().UTC(), completionErr.Error()); err != nil {
			return false, errors.Join(completionErr, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit mention task transaction: %w", err)
	}

	taskLogger := worker.logger.With(
		"task_id", task.ID,
		"conversation_message_id", task.ConversationMessageID,
		"attempt", task.Attempts+1,
	)
	if completionErr != nil {
		taskLogger.WarnContext(ctx, "user mention task failed", "error", completionErr)
	} else {
		if created {
			worker.notifier.NotifyLists([]int64{task.RecipientUserID})
		}

		taskLogger.InfoContext(ctx, "user mention task completed")
	}

	return true, nil
}

func recordUserMentionFailure(ctx context.Context, queue *repository.TaskQueueRepository, task taskqueue.UserMentionTask, now time.Time, lastError string) error {
	retryDelays := [...]time.Duration{
		5 * time.Second,
		30 * time.Second,
		2 * time.Minute,
		5 * time.Minute,
		5 * time.Minute,
	}

	if task.Attempts >= len(retryDelays) {
		return queue.MarkFailed(ctx, task.ID, now, lastError)
	}

	return queue.ScheduleRetry(ctx, task.ID, now.Add(retryDelays[task.Attempts]), lastError)
}
