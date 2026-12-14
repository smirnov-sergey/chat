-- +goose Up

CREATE TABLE task_queue
(
    id           BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    kind         TEXT        NOT NULL,
    attempts     INTEGER     NOT NULL DEFAULT 0,
    last_error   TEXT,
    available_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    failed_at    TIMESTAMPTZ,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),

    CONSTRAINT task_queue_kind_check CHECK (kind IN ('notify_user_mention')),
    CONSTRAINT task_queue_attempts_check CHECK (attempts >= 0)
);

CREATE INDEX task_queue_available_idx
    ON task_queue (kind, available_at, id)
    WHERE failed_at IS NULL;

CREATE TABLE task_queue_user_mentions
(
    task_id                 BIGINT PRIMARY KEY,
    conversation_message_id BIGINT NOT NULL,
    recipient_user_id       BIGINT NOT NULL,

    CONSTRAINT task_queue_user_mentions_task_fkey
        FOREIGN KEY (task_id) REFERENCES task_queue (id) ON DELETE CASCADE,
    CONSTRAINT task_queue_user_mentions_message_fkey
        FOREIGN KEY (conversation_message_id) REFERENCES conversations_messages (id),
    CONSTRAINT task_queue_user_mentions_recipient_fkey
        FOREIGN KEY (recipient_user_id) REFERENCES users (id),
    CONSTRAINT task_queue_user_mentions_message_recipient_unique
        UNIQUE (conversation_message_id, recipient_user_id)
);

COMMENT ON TABLE task_queue IS 'Очередь фоновых задач';
COMMENT ON COLUMN task_queue.id IS 'Идентификатор задачи';
COMMENT ON COLUMN task_queue.kind IS 'Вид фоновой задачи';
COMMENT ON COLUMN task_queue.attempts IS 'Количество неудачных попыток';
COMMENT ON COLUMN task_queue.last_error IS 'Причина последнего сбоя';
COMMENT ON COLUMN task_queue.available_at IS 'Время, с которого задачу можно взять в обработку';
COMMENT ON COLUMN task_queue.failed_at IS 'Время окончательного сбоя, NULL до исчерпания попыток';
COMMENT ON COLUMN task_queue.created_at IS 'Время постановки задачи в очередь';

COMMENT ON TABLE task_queue_user_mentions IS 'Данные задач на создание уведомлений об упоминаниях';
COMMENT ON COLUMN task_queue_user_mentions.task_id IS 'Идентификатор задачи в очереди';
COMMENT ON COLUMN task_queue_user_mentions.conversation_message_id IS 'Сообщение с упоминанием';
COMMENT ON COLUMN task_queue_user_mentions.recipient_user_id IS 'Пользователь, упомянутый в сообщении';
