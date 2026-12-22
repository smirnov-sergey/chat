-- +goose Up

CREATE TABLE conversations_messages_deletions
(
    conversation_message_id BIGINT      NOT NULL REFERENCES conversations_messages (id),
    user_id                 BIGINT      NOT NULL REFERENCES users (id),
    deleted_at              TIMESTAMPTZ NOT NULL,

    PRIMARY KEY (conversation_message_id, user_id)
);

COMMENT ON TABLE conversations_messages_deletions IS 'Персональные удаления сообщений';
COMMENT ON COLUMN conversations_messages_deletions.deleted_at IS 'Дата удаления сообщения у пользователя';
