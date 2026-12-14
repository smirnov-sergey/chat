-- +goose Up

ALTER TABLE conversations_messages
    DROP CONSTRAINT conversations_messages_kind_check,
    ADD CONSTRAINT conversations_messages_kind_check
        CHECK (kind IN ('sent', 'joined_by_link', 'joined_by_invitation', 'left_group', 'removed_from_group'));

COMMENT ON COLUMN conversations_messages.sender_user_id IS 'Автор сообщения или инициатор события в системной записи';
