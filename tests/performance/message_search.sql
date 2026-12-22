\set ON_ERROR_STOP on
\timing off

BEGIN;
CREATE SCHEMA chat_message_search_perf;
SET LOCAL search_path = chat_message_search_perf, pg_catalog;

CREATE TABLE users (
    id BIGINT PRIMARY KEY,
    username TEXT NOT NULL
);

CREATE TABLE conversations_messages (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    conversation_id BIGINT NOT NULL,
    sender_user_id BIGINT NOT NULL REFERENCES users (id),
    client_message_id UUID NOT NULL,
    kind TEXT NOT NULL,
    text TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX conversations_messages_conversation_id_id_idx
    ON conversations_messages (conversation_id, id);
CREATE UNIQUE INDEX conversations_messages_client_message_id_idx
    ON conversations_messages (conversation_id, sender_user_id, client_message_id)
    WHERE client_message_id IS NOT NULL;

INSERT INTO users (id, username)
SELECT n, 'user_' || n FROM generate_series(1, 10) AS n;

-- Interleave messages from conversations of different sizes.
INSERT INTO conversations_messages (conversation_id, sender_user_id, client_message_id, kind, text, created_at)
SELECT sizes.id, 1 + n % 10, gen_random_uuid(), 'sent',
       'message ' || n || ' ' || repeat(md5(n::text), 4) ||
       CASE WHEN n % 10 = 0 THEN ' commonneedle' ELSE '' END ||
       CASE WHEN n % 10000 = 1 THEN ' rareneedle' ELSE '' END,
       now()
FROM generate_series(1, 1000000) AS n
JOIN (VALUES (1, 1000), (2, 10000), (3, 100000), (4, 1000000)) AS sizes(id, message_count)
    ON n <= sizes.message_count
ORDER BY n, sizes.id;

ANALYZE users;
ANALYZE conversations_messages;

SELECT version();
SELECT conversation_id, count(*) AS messages
FROM conversations_messages GROUP BY conversation_id ORDER BY conversation_id;

PREPARE search_first(BIGINT, TEXT, TEXT, INTEGER) AS
SELECT m.id, m.conversation_id, m.sender_user_id, u.username, m.client_message_id::text, m.kind, m.text, m.created_at
FROM conversations_messages AS m
JOIN users AS u ON u.id = m.sender_user_id
WHERE m.conversation_id = $1 AND m.kind = $2 AND m.text ILIKE $3
ORDER BY m.id DESC LIMIT $4;

PREPARE search_next(BIGINT, TEXT, TEXT, BIGINT, INTEGER) AS
SELECT m.id, m.conversation_id, m.sender_user_id, u.username, m.client_message_id::text, m.kind, m.text, m.created_at
FROM conversations_messages AS m
JOIN users AS u ON u.id = m.sender_user_id
WHERE m.conversation_id = $1 AND m.kind = $2 AND m.text ILIKE $3 AND m.id < $4
ORDER BY m.id DESC LIMIT $5;

-- Record the execution plans of common, rare and absent matches for each conversation.
SELECT format('SELECT %L AS scenario; EXPLAIN (ANALYZE, BUFFERS, TIMING OFF) EXECUTE search_first(%s, %L, %L, 51);',
              sizes.message_count || ' rows / ' || terms.label, sizes.id, 'sent', terms.pattern)
FROM (VALUES (1, 1000), (2, 10000), (3, 100000), (4, 1000000)) AS sizes(id, message_count)
CROSS JOIN (VALUES (1, 'common', '%commonneedle%'), (2, 'rare', '%rareneedle%'), (3, 'absent', '%absentneedle%')) AS terms(position, label, pattern)
ORDER BY sizes.id, terms.position
\gexec

SELECT '1000000 rows / next page, common' AS scenario;
SELECT id AS cursor_id
FROM conversations_messages
WHERE conversation_id = 4 AND kind = 'sent' AND text ILIKE '%commonneedle%'
ORDER BY id DESC OFFSET 49 LIMIT 1
\gset
EXPLAIN (ANALYZE, BUFFERS, TIMING OFF) EXECUTE search_next(4, 'sent', '%commonneedle%', :cursor_id, 51);

DEALLOCATE search_first;
DEALLOCATE search_next;
ROLLBACK;
