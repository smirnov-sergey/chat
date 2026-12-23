-- +goose Up

ALTER TABLE conversations_messages
    ADD COLUMN original_text_hash BYTEA,
    ADD CONSTRAINT conversations_messages_original_text_hash_check
        CHECK (
            original_text_hash IS NULL
            OR (kind = 'sent' AND edited_at IS NOT NULL AND deleted_at IS NULL AND octet_length(original_text_hash) = 32)
        );

COMMENT ON COLUMN conversations_messages.original_text_hash IS 'SHA-256 первоначального текста, сохраняемый при первом редактировании для проверки повтора отправки';
