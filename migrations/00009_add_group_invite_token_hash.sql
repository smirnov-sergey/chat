-- +goose Up

ALTER TABLE conversations_group
    ADD COLUMN invite_token_hash BYTEA,
    ADD CONSTRAINT conversations_group_invite_token_hash_key UNIQUE (invite_token_hash),
    ADD CONSTRAINT conversations_group_invite_token_hash_length CHECK (octet_length(invite_token_hash) = 32);

COMMENT ON COLUMN conversations_group.invite_token_hash IS 'SHA-256-хеш действующего токена приглашения; NULL означает отсутствие ссылки';
