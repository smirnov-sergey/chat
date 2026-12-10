-- +goose Up

DROP INDEX conversations_messages_conversation_id_id_idx;

CREATE UNIQUE INDEX conversations_messages_conversation_id_id_idx
    ON conversations_messages (conversation_id, id);

ALTER TABLE conversations_members
    ADD COLUMN last_read_message_id BIGINT,
    ADD CONSTRAINT conversations_members_last_read_message_id_check CHECK (last_read_message_id > 0),
    ADD CONSTRAINT conversations_members_last_read_message_fkey
        FOREIGN KEY (conversation_id, last_read_message_id) REFERENCES conversations_messages (conversation_id, id);

COMMENT ON COLUMN conversations_members.last_read_message_id IS 'ID последней подтверждённой записи истории; NULL до первого подтверждения';
