-- +goose Up

ALTER TABLE conversations_messages
    ADD COLUMN client_message_id UUID,
    ADD CONSTRAINT conversations_messages_client_message_id_check
        CHECK (kind = 'sent' OR client_message_id IS NULL);

CREATE UNIQUE INDEX conversations_messages_client_message_id_idx
    ON conversations_messages (conversation_id, sender_user_id, client_message_id)
    WHERE client_message_id IS NOT NULL;

COMMENT ON COLUMN conversations_messages.client_message_id IS 'Идентификатор попытки отправки сообщения, заданный клиентом';
