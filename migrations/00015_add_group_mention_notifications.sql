-- +goose Up

ALTER TABLE notifications
    ADD COLUMN conversation_message_id BIGINT,
    DROP CONSTRAINT notifications_kind_check,
    ADD CONSTRAINT notifications_kind_check
        CHECK (kind IN ('group_invitation', 'group_transfer_ownership', 'user_mention')),
    ADD CONSTRAINT notifications_mention_message_check
        CHECK (
            CASE WHEN kind = 'user_mention' THEN conversation_message_id IS NOT NULL
                 ELSE TRUE
            END
        ),
    ADD CONSTRAINT notifications_conversation_message_fkey
        FOREIGN KEY (conversation_id, conversation_message_id)
        REFERENCES conversations_messages (conversation_id, id);

CREATE UNIQUE INDEX notifications_user_mention_unique
    ON notifications (conversation_message_id, recipient_user_id)
    WHERE kind = 'user_mention';

COMMENT ON COLUMN notifications.conversation_message_id IS 'ID сообщения, к которому относится уведомление';
