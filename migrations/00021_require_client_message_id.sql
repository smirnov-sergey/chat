-- +goose Up

UPDATE conversations_messages
SET client_message_id = gen_random_uuid()
WHERE kind = 'sent'
  AND client_message_id IS NULL;

ALTER TABLE conversations_messages
    DROP CONSTRAINT conversations_messages_client_message_id_check,
    ADD CONSTRAINT conversations_messages_client_message_id_check
        CHECK (
            (kind = 'sent' AND client_message_id IS NOT NULL)
            OR (kind <> 'sent' AND client_message_id IS NULL)
        );
