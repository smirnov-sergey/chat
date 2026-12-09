-- +goose Up

ALTER TABLE conversations_messages
    ADD COLUMN kind TEXT NOT NULL DEFAULT 'sent',
    ADD CONSTRAINT conversations_messages_kind_check CHECK (kind IN ('sent', 'joined_by_link'));

COMMENT ON COLUMN conversations_messages.kind IS 'Вид записи в истории переписки';
COMMENT ON COLUMN conversations_messages.sender_user_id IS 'Автор сообщения или пользователь, вступивший по ссылке';
