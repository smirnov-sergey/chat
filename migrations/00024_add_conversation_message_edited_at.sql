-- +goose Up

ALTER TABLE conversations_messages
    ADD COLUMN edited_at TIMESTAMPTZ,
    ADD CONSTRAINT conversations_messages_edited_at_check
        CHECK (edited_at IS NULL OR kind = 'sent');

COMMENT ON COLUMN conversations_messages.edited_at IS 'Дата последнего редактирования сообщения';
