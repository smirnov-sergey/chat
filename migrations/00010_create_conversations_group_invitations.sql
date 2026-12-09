-- +goose Up

CREATE TABLE conversations_group_invitations
(
    conversation_id BIGINT      NOT NULL REFERENCES conversations_group (conversation_id),
    user_id         BIGINT      NOT NULL REFERENCES users (id),
    status          TEXT        NOT NULL DEFAULT 'pending',
    created_at      TIMESTAMPTZ NOT NULL,

    PRIMARY KEY (conversation_id, user_id),
    CONSTRAINT conversations_group_invitations_status CHECK (status IN ('pending', 'accepted', 'declined'))
);

CREATE INDEX conversations_group_invitations_pending_user_idx
    ON conversations_group_invitations (user_id, created_at DESC, conversation_id DESC)
    WHERE status = 'pending';

COMMENT ON TABLE conversations_group_invitations IS 'Персональные приглашения в групповые переписки';
