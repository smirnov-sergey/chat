-- +goose Up

CREATE TABLE notifications
(
    id                BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    conversation_id   BIGINT      NOT NULL,
    recipient_user_id BIGINT      NOT NULL,
    kind              TEXT        NOT NULL,
    read_at           TIMESTAMPTZ,
    created_at        TIMESTAMPTZ NOT NULL,

    CONSTRAINT notifications_recipient_user_fkey
        FOREIGN KEY (recipient_user_id) REFERENCES users (id),
    CONSTRAINT notifications_conversation_fkey
        FOREIGN KEY (conversation_id) REFERENCES conversations (id),
    CONSTRAINT notifications_kind_check
        CHECK (kind IN ('group_invitation'))
);

CREATE UNIQUE INDEX notifications_group_invitation_unique
    ON notifications (conversation_id, recipient_user_id)
    WHERE kind = 'group_invitation';

CREATE INDEX notifications_recipient_created_idx
    ON notifications (recipient_user_id, created_at DESC, id DESC);

COMMENT ON TABLE notifications IS 'История уведомлений пользователя';
COMMENT ON COLUMN notifications.id IS 'Идентификатор уведомления';
COMMENT ON COLUMN notifications.conversation_id IS 'ID переписки, к которой относится уведомление';
COMMENT ON COLUMN notifications.recipient_user_id IS 'Пользователь, которому адресовано уведомление';
COMMENT ON COLUMN notifications.kind IS 'Тип события';
COMMENT ON COLUMN notifications.read_at IS 'Время первого прочтения. NULL означает, что уведомление ещё не прочитано';
COMMENT ON COLUMN notifications.created_at IS 'Время создания уведомления';
