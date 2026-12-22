-- +goose Up

ALTER TABLE conversations_messages
    ADD COLUMN deleted_at TIMESTAMPTZ,
    ALTER COLUMN text DROP NOT NULL,
    ADD CONSTRAINT conversations_messages_deletion_check
        CHECK (
            (deleted_at IS NULL AND text IS NOT NULL)
            OR (deleted_at IS NOT NULL AND kind = 'sent' AND text IS NULL)
        );

COMMENT ON COLUMN conversations_messages.deleted_at IS 'Дата удаления сообщения для всех участников';
