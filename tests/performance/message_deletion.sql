\set ON_ERROR_STOP on
\timing off

BEGIN;
CREATE SCHEMA chat_message_deletion_perf;
SET LOCAL search_path = chat_message_deletion_perf, pg_catalog;

-- Columns and indexes used by the message and conversation repositories.
CREATE TABLE users (
    id BIGINT PRIMARY KEY,
    username TEXT NOT NULL,
    name TEXT NOT NULL
);

CREATE TABLE conversations (
    id BIGINT PRIMARY KEY,
    type TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE conversations_messages (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    conversation_id BIGINT NOT NULL REFERENCES conversations (id),
    sender_user_id BIGINT NOT NULL REFERENCES users (id),
    client_message_id UUID,
    kind TEXT NOT NULL,
    text TEXT,
    created_at TIMESTAMPTZ NOT NULL,
    deleted_at TIMESTAMPTZ,
    CONSTRAINT conversations_messages_deletion_check CHECK (
        (deleted_at IS NULL AND text IS NOT NULL)
        OR (deleted_at IS NOT NULL AND kind = 'sent' AND text IS NULL)
    )
);

CREATE UNIQUE INDEX conversations_messages_conversation_id_id_idx
    ON conversations_messages (conversation_id, id);
CREATE UNIQUE INDEX conversations_messages_client_message_id_idx
    ON conversations_messages (conversation_id, sender_user_id, client_message_id)
    WHERE client_message_id IS NOT NULL;

CREATE TABLE conversations_messages_deletions (
    conversation_message_id BIGINT NOT NULL REFERENCES conversations_messages (id),
    user_id BIGINT NOT NULL REFERENCES users (id),
    deleted_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (conversation_message_id, user_id)
);

CREATE TABLE conversations_members (
    conversation_id BIGINT NOT NULL REFERENCES conversations (id),
    user_id BIGINT NOT NULL REFERENCES users (id),
    last_read_message_id BIGINT,
    PRIMARY KEY (conversation_id, user_id),
    FOREIGN KEY (conversation_id, last_read_message_id) REFERENCES conversations_messages (conversation_id, id)
);

CREATE INDEX conversations_members_user_id_conversation_id_idx
    ON conversations_members (user_id, conversation_id);

CREATE TABLE conversations_direct (
    conversation_id BIGINT PRIMARY KEY REFERENCES conversations (id),
    low_user_id BIGINT NOT NULL REFERENCES users (id),
    high_user_id BIGINT NOT NULL REFERENCES users (id),
    UNIQUE (low_user_id, high_user_id)
);

CREATE TABLE conversations_group (
    conversation_id BIGINT PRIMARY KEY REFERENCES conversations (id),
    owner_user_id BIGINT NOT NULL,
    name TEXT NOT NULL,
    FOREIGN KEY (conversation_id, owner_user_id) REFERENCES conversations_members (conversation_id, user_id)
);

INSERT INTO users (id, username, name)
SELECT n, 'user_' || n, 'User ' || n FROM generate_series(1, 10) AS n;

-- Two large groups and 100 smaller ones, 1,200,000 interleaved messages in total.
INSERT INTO conversations (id, type, created_at)
SELECT n, 'group', now() FROM generate_series(1, 102) AS n;

INSERT INTO conversations_members (conversation_id, user_id)
SELECT c.id, u.id FROM conversations c CROSS JOIN users u;

INSERT INTO conversations_group (conversation_id, owner_user_id, name)
SELECT id, 1, 'Group ' || id FROM conversations;

INSERT INTO conversations_messages (conversation_id, sender_user_id, client_message_id, kind, text, created_at)
SELECT c.id, 1 + n % 10, gen_random_uuid(), 'sent',
       'message ' || n || ' ' || repeat(md5(n::text), 4) ||
       CASE WHEN n % 11 = 0 THEN ' commonneedle' ELSE '' END ||
       CASE WHEN n % 10000 = 1 THEN ' rareneedle' ELSE '' END,
       now() - (1000000 - n) * interval '1 second'
FROM conversations c
CROSS JOIN LATERAL generate_series(1, CASE c.id WHEN 1 THEN 1000000 WHEN 2 THEN 100000 ELSE 1000 END) AS n
ORDER BY n, c.id;

-- Place read markers 500 messages before the newest message in each group.
UPDATE conversations_members member
SET last_read_message_id = marker.id
FROM conversations c
CROSS JOIN LATERAL (
    SELECT m.id FROM conversations_messages m
    WHERE m.conversation_id = c.id ORDER BY m.id DESC OFFSET 500 LIMIT 1
) marker
WHERE member.conversation_id = c.id;

ANALYZE users;
ANALYZE conversations;
ANALYZE conversations_members;
ANALYZE conversations_direct;
ANALYZE conversations_group;
ANALYZE conversations_messages;
ANALYZE conversations_messages_deletions;

SELECT version();
SELECT count(*) AS messages FROM conversations_messages;
SELECT count(*) AS groups FROM conversations;

-- Prepare old and current query variants with the same projections and pagination.
CREATE TEMP TABLE benchmark_variants (name TEXT, history_filter TEXT, list_filter TEXT, retry_text TEXT);
INSERT INTO benchmark_variants VALUES
    ('baseline', '', '', 'm.text'),
    ('visible',
     'AND m.deleted_at IS NULL AND NOT EXISTS (SELECT 1 FROM conversations_messages_deletions d WHERE d.conversation_message_id = m.id AND d.user_id = $2)',
     'AND cm.deleted_at IS NULL AND NOT EXISTS (SELECT 1 FROM conversations_messages_deletions deletion WHERE deletion.conversation_message_id = cm.id AND deletion.user_id = m.user_id)',
     'CASE WHEN m.deleted_at IS NOT NULL OR EXISTS (SELECT 1 FROM conversations_messages_deletions d WHERE d.conversation_message_id = m.id AND d.user_id = $2) THEN NULL ELSE m.text END');

SELECT format($query$
    PREPARE history_first_%s(BIGINT, BIGINT, INTEGER) AS
    SELECT m.id, m.conversation_id, m.sender_user_id, u.username, m.client_message_id::text, m.kind, m.text, m.created_at
    FROM conversations_messages m JOIN users u ON u.id = m.sender_user_id
    WHERE m.conversation_id = $1 %s
    ORDER BY m.id DESC LIMIT $3;

    PREPARE history_before_%s(BIGINT, BIGINT, BIGINT, INTEGER) AS
    SELECT m.id, m.conversation_id, m.sender_user_id, u.username, m.client_message_id::text, m.kind, m.text, m.created_at
    FROM conversations_messages m JOIN users u ON u.id = m.sender_user_id
    WHERE m.conversation_id = $1 %s AND m.id < $3
    ORDER BY m.id DESC LIMIT $4;

    PREPARE history_after_%s(BIGINT, BIGINT, BIGINT, INTEGER) AS
    SELECT m.id, m.conversation_id, m.sender_user_id, u.username, m.client_message_id::text, m.kind, m.text, m.created_at
    FROM conversations_messages m JOIN users u ON u.id = m.sender_user_id
    WHERE m.conversation_id = $1 %s AND m.id > $3
    ORDER BY m.id ASC LIMIT $4;

    PREPARE search_%s(BIGINT, BIGINT, TEXT, TEXT, INTEGER) AS
    SELECT m.id, m.conversation_id, m.sender_user_id, u.username, m.client_message_id::text, m.kind, m.text, m.created_at
    FROM conversations_messages m JOIN users u ON u.id = m.sender_user_id
    WHERE m.conversation_id = $1 %s AND m.kind = $3 AND m.text ILIKE $4
    ORDER BY m.id DESC LIMIT $5;

    PREPARE retry_%s(BIGINT, BIGINT, UUID) AS
    SELECT m.id, m.conversation_id, m.sender_user_id, u.username, m.client_message_id::text, m.kind, %s, m.created_at
    FROM conversations_messages m JOIN users u ON u.id = m.sender_user_id
    WHERE m.conversation_id = $1 AND m.sender_user_id = $2 AND m.client_message_id = $3;
    $query$, name, history_filter, name, history_filter, name, history_filter, name, history_filter, name, retry_text)
FROM benchmark_variants
\gexec

-- Keep the deletion baseline and compare identical visibility filters
-- with literal and bound conversation types and message kind.
WITH list_variants AS (
    SELECT name, list_filter, 'BIGINT' AS parameter_types,
           quote_literal('personal') AS personal_type,
           quote_literal('direct') AS direct_type,
           quote_literal('group') AS group_type,
           quote_literal('sent') AS sent_kind
    FROM benchmark_variants
    UNION ALL
    SELECT 'visible_bind', list_filter, 'BIGINT, TEXT, TEXT, TEXT, TEXT',
           '$3', '$4', '$5', '$2'
    FROM benchmark_variants WHERE name = 'visible'
)
SELECT format($query$
    PREPARE conversation_list_%1$s(%2$s) AS
    SELECT c.id, c.type, c.created_at,
           CASE c.type WHEN %3$s THEN 'Избранное' WHEN %4$s THEN u.name WHEN %5$s THEN g.name END AS title,
           last_message.id, last_message.sender_user_id, last_message.client_message_id::text,
           last_message.kind, last_message.text, last_message.created_at, first_unread.id,
           peer.last_read_message_id, group_read.max_read_message_id
    FROM conversations c
        JOIN conversations_members m ON m.conversation_id = c.id
        LEFT JOIN conversations_direct d ON d.conversation_id = c.id AND c.type = %4$s
        LEFT JOIN users u ON u.id = CASE WHEN d.low_user_id = $1 THEN d.high_user_id ELSE d.low_user_id END
        LEFT JOIN conversations_members peer ON peer.conversation_id = d.conversation_id AND peer.user_id = u.id
        LEFT JOIN conversations_group g ON g.conversation_id = c.id AND c.type = %5$s
        LEFT JOIN LATERAL (
            SELECT MAX(other_member.last_read_message_id) AS max_read_message_id
            FROM conversations_members other_member
            WHERE c.type = %5$s AND other_member.conversation_id = c.id AND other_member.user_id <> m.user_id
        ) group_read ON true
        LEFT JOIN LATERAL (
            SELECT cm.id, cm.sender_user_id, cm.client_message_id, cm.kind, cm.text, cm.created_at
            FROM conversations_messages cm
            WHERE cm.conversation_id = c.id %7$s
            ORDER BY cm.id DESC LIMIT 1
        ) last_message ON true
        LEFT JOIN LATERAL (
            SELECT cm.id FROM conversations_messages cm
            WHERE c.type <> %3$s AND cm.conversation_id = c.id
              AND cm.id > COALESCE(m.last_read_message_id, 0)
              AND cm.sender_user_id <> m.user_id AND cm.kind = %6$s %7$s
            ORDER BY cm.id LIMIT 1
        ) first_unread ON true
    WHERE m.user_id = $1
    ORDER BY COALESCE(last_message.created_at, c.created_at) DESC, c.id DESC;
    $query$, name, parameter_types, personal_type, direct_type, group_type, sent_kind, list_filter)
FROM list_variants
\gexec

CREATE TEMP TABLE benchmark_cases (position INTEGER, label TEXT, query_name TEXT, arguments TEXT);
INSERT INTO benchmark_cases VALUES
    (1, 'small history', 'history_first', '3, 1, 51'),
    (2, 'large history', 'history_first', '1, 1, 51'),
    (3, 'large common search', 'search', '1, 1, ''sent'', ''%commonneedle%'', 51'),
    (4, 'large rare search', 'search', '1, 1, ''sent'', ''%rareneedle%'', 51'),
    (5, 'large absent search', 'search', '1, 1, ''sent'', ''%absentneedle%'', 51'),
    (6, 'conversation list', 'conversation_list', '1');

INSERT INTO benchmark_cases
SELECT 7, 'older history', 'history_before', format('1, 1, %s, 51', last_read_message_id)
FROM conversations_members WHERE conversation_id = 1 AND user_id = 1;

INSERT INTO benchmark_cases
SELECT 8, 'catch-up history', 'history_after', format('1, 1, %s, 51', last_read_message_id)
FROM conversations_members WHERE conversation_id = 1 AND user_id = 1;

INSERT INTO benchmark_cases
SELECT 9, 'idempotent send lookup', 'retry', format('1, 1, %L', client_message_id)
FROM conversations_messages WHERE conversation_id = 1 AND sender_user_id = 1
ORDER BY id DESC LIMIT 1;

-- Compare old and current SQL before any deletion, with both plan types.
SELECT format('SET LOCAL plan_cache_mode = %s; SELECT %L AS scenario; EXPLAIN (ANALYZE, BUFFERS, TIMING OFF) EXECUTE %s_%s(%s);',
              mode, 'clean / ' || mode || ' / ' || name || ' / ' || label, query_name, name, arguments)
FROM benchmark_cases
CROSS JOIN benchmark_variants
CROSS JOIN (VALUES ('force_custom_plan'), ('force_generic_plan')) AS modes(mode)
ORDER BY mode, position, name
\gexec

SELECT format('SET LOCAL plan_cache_mode = %s; SELECT %L AS scenario; EXPLAIN (ANALYZE, BUFFERS, TIMING OFF) EXECUTE conversation_list_visible_bind(1, ''sent'', ''personal'', ''direct'', ''group'');',
              mode, 'clean / ' || mode || ' / visible_bind / conversation list')
FROM (VALUES ('force_custom_plan'), ('force_generic_plan')) AS modes(mode)
ORDER BY mode
\gexec

-- Spread global deletions and author-only deletions across all groups.
UPDATE conversations_messages SET deleted_at = now(), text = NULL WHERE id % 19 = 0;
INSERT INTO conversations_messages_deletions (conversation_message_id, user_id, deleted_at)
SELECT id, sender_user_id, now() FROM conversations_messages
WHERE deleted_at IS NULL AND id % 11 = 0;

ANALYZE conversations_messages;
ANALYZE conversations_messages_deletions;

SELECT count(*) FILTER (WHERE deleted_at IS NOT NULL) AS globally_deleted FROM conversations_messages;
SELECT count(*) AS personal_deletions, count(*) FILTER (WHERE user_id = 1) AS personal_deletions_of_viewer
FROM conversations_messages_deletions;

SELECT format('SET LOCAL plan_cache_mode = %s; SELECT %L AS scenario; EXPLAIN (ANALYZE, BUFFERS, TIMING OFF) EXECUTE %s_visible(%s);',
              mode, 'with deletions / ' || mode || ' / ' || label, query_name, arguments)
FROM benchmark_cases
CROSS JOIN (VALUES ('force_custom_plan'), ('force_generic_plan')) AS modes(mode)
ORDER BY mode, position
\gexec

SELECT format('SET LOCAL plan_cache_mode = %s; SELECT %L AS scenario; EXPLAIN (ANALYZE, BUFFERS, TIMING OFF) EXECUTE conversation_list_visible_bind(1, ''sent'', ''personal'', ''direct'', ''group'');',
              mode, 'with deletions / ' || mode || ' / visible_bind / conversation list')
FROM (VALUES ('force_custom_plan'), ('force_generic_plan')) AS modes(mode)
ORDER BY mode
\gexec

-- All 500 unread messages in the largest group are now globally deleted.
-- The latest visible message requires skipping that entire range.
UPDATE conversations_messages SET deleted_at = now(), text = NULL
WHERE conversation_id = 1 AND deleted_at IS NULL AND id > (
    SELECT last_read_message_id FROM conversations_members WHERE conversation_id = 1 AND user_id = 1
);
ANALYZE conversations_messages;

SELECT format('SET LOCAL plan_cache_mode = %s; SELECT %L AS scenario; EXPLAIN (ANALYZE, BUFFERS, TIMING OFF) EXECUTE %s_visible(%s);',
              mode, 'deleted tail / ' || mode || ' / ' || label, query_name, arguments)
FROM benchmark_cases
CROSS JOIN (VALUES ('force_custom_plan'), ('force_generic_plan')) AS modes(mode)
WHERE position IN (2, 6, 8, 9)
ORDER BY mode, position
\gexec

SELECT format('SET LOCAL plan_cache_mode = %s; SELECT %L AS scenario; EXPLAIN (ANALYZE, BUFFERS, TIMING OFF) EXECUTE conversation_list_visible_bind(1, ''sent'', ''personal'', ''direct'', ''group'');',
              mode, 'deleted tail / ' || mode || ' / visible_bind / conversation list')
FROM (VALUES ('force_custom_plan'), ('force_generic_plan')) AS modes(mode)
ORDER BY mode
\gexec

DEALLOCATE ALL;
ROLLBACK;
