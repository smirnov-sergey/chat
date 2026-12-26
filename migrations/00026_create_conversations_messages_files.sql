-- +goose Up

CREATE TABLE conversations_messages_files
(
    id                      BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    conversation_message_id BIGINT  NOT NULL UNIQUE REFERENCES conversations_messages (id),
    storage_key             UUID    NOT NULL UNIQUE,
    filename                TEXT    NOT NULL CHECK (btrim(filename) <> ''),
    size                    BIGINT  NOT NULL CHECK (size > 0),
    mime_type               TEXT    NOT NULL CHECK (btrim(mime_type) <> ''),
    file_sha256             BYTEA   NOT NULL CHECK (octet_length(file_sha256) = 32),
    metadata                JSONB   NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(metadata) = 'object')
);

COMMENT ON TABLE conversations_messages_files IS 'Файлы сообщений переписок';
COMMENT ON COLUMN conversations_messages_files.storage_key IS 'Внутренний ключ файла в хранилище';
COMMENT ON COLUMN conversations_messages_files.filename IS 'Исходное имя файла';
COMMENT ON COLUMN conversations_messages_files.size IS 'Размер файла в байтах';
COMMENT ON COLUMN conversations_messages_files.mime_type IS 'Подтверждённый тип содержимого файла';
COMMENT ON COLUMN conversations_messages_files.file_sha256 IS 'SHA-256 исходных байтов файла';
COMMENT ON COLUMN conversations_messages_files.metadata IS 'Метаданные, зависящие от формата файла';
