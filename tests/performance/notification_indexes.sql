\set ON_ERROR_STOP on
\timing off

BEGIN;
CREATE SCHEMA chat_notification_indexes_perf;
SET LOCAL search_path = chat_notification_indexes_perf, pg_catalog;

CREATE TABLE users (
    id BIGINT PRIMARY KEY,
    username TEXT COLLATE "C" NOT NULL UNIQUE
);

-- Columns and indexes relevant to notification lookup, deletion and conflict inference.
CREATE TABLE notifications (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    conversation_id BIGINT NOT NULL,
    recipient_user_id BIGINT NOT NULL,
    kind TEXT NOT NULL,
    conversation_message_id BIGINT,
    read_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL
);

CREATE UNIQUE INDEX notifications_group_invitation_unique
    ON notifications (conversation_id, recipient_user_id)
    WHERE kind = 'group_invitation';
CREATE UNIQUE INDEX notifications_user_mention_unique
    ON notifications (conversation_message_id, recipient_user_id)
    WHERE kind = 'user_mention';
CREATE INDEX notifications_recipient_created_idx
    ON notifications (recipient_user_id, created_at DESC, id DESC);

INSERT INTO users (id, username)
SELECT n, 'user_' || n FROM generate_series(1, 100) AS n;

INSERT INTO notifications (conversation_id, recipient_user_id, kind, created_at)
SELECT n, 1 + n % 100, 'group_invitation', now()
FROM generate_series(1, 50000) AS n
UNION ALL
SELECT n, 1 + n % 100, 'group_transfer_ownership', now()
FROM generate_series(1, 50000) AS n;

INSERT INTO notifications (conversation_id, recipient_user_id, kind, conversation_message_id, created_at)
SELECT 1 + message_id % 100, recipient_id, 'user_mention', message_id, now()
FROM generate_series(1, 10000) AS message_id
CROSS JOIN generate_series(1, 5) AS recipient_id;

ANALYZE users;
ANALYZE notifications;

SELECT version();
SELECT kind, count(*) FROM notifications GROUP BY kind ORDER BY kind;

-- The existence predicate used when selecting recipients of mention tasks.
PREPARE mention_exists_literal(BIGINT, BIGINT) AS
SELECT EXISTS (
    SELECT 1 FROM notifications n
    WHERE n.conversation_message_id = $1 AND n.recipient_user_id = $2
      AND n.kind = 'user_mention'
);

PREPARE mention_exists_parameter(BIGINT, BIGINT, TEXT) AS
SELECT EXISTS (
    SELECT 1 FROM notifications n
    WHERE n.conversation_message_id = $1 AND n.recipient_user_id = $2
      AND n.kind = $3
);

-- The deletion query used when editing or deleting a message.
PREPARE delete_mentions_literal(BIGINT, TEXT[]) AS
DELETE FROM notifications
WHERE conversation_message_id = $1
  AND kind = 'user_mention'
  AND NOT EXISTS (
      SELECT 1 FROM users recipient
      WHERE recipient.id = notifications.recipient_user_id
        AND recipient.username = ANY($2)
  );

PREPARE delete_mentions_parameter(BIGINT, TEXT, TEXT[]) AS
DELETE FROM notifications
WHERE conversation_message_id = $1
  AND kind = $2
  AND NOT EXISTS (
      SELECT 1 FROM users recipient
      WHERE recipient.id = notifications.recipient_user_id
        AND recipient.username = ANY($3)
  );

-- VALUES isolates conflict inference from the queue's INSERT ... SELECT.
PREPARE insert_mention_literal(BIGINT, BIGINT, TEXT, BIGINT) AS
INSERT INTO notifications (conversation_id, recipient_user_id, kind, conversation_message_id, created_at)
VALUES ($1, $2, $3, $4, now())
ON CONFLICT (conversation_message_id, recipient_user_id)
WHERE kind = 'user_mention' DO NOTHING;

PREPARE insert_mention_parameter(BIGINT, BIGINT, TEXT, BIGINT) AS
INSERT INTO notifications (conversation_id, recipient_user_id, kind, conversation_message_id, created_at)
VALUES ($1, $2, $3, $4, now())
ON CONFLICT (conversation_message_id, recipient_user_id)
WHERE kind = $3 DO NOTHING;

\echo 'Custom plans'
SET LOCAL plan_cache_mode = force_custom_plan;
EXPLAIN (ANALYZE, BUFFERS, TIMING OFF) EXECUTE mention_exists_literal(5000, 1);
EXPLAIN (ANALYZE, BUFFERS, TIMING OFF) EXECUTE mention_exists_parameter(5000, 1, 'user_mention');

-- Roll back every deletion so each variant observes the same rows.
SAVEPOINT deletion;
EXPLAIN (ANALYZE, BUFFERS, TIMING OFF) EXECUTE delete_mentions_literal(5000, ARRAY['user_1']);
ROLLBACK TO SAVEPOINT deletion;
EXPLAIN (ANALYZE, BUFFERS, TIMING OFF) EXECUTE delete_mentions_parameter(5000, 'user_mention', ARRAY['user_1']);
ROLLBACK TO SAVEPOINT deletion;
RELEASE SAVEPOINT deletion;

EXPLAIN (COSTS OFF) EXECUTE insert_mention_literal(1, 1, 'user_mention', 5000);
EXPLAIN (COSTS OFF) EXECUTE insert_mention_parameter(1, 1, 'user_mention', 5000);

\echo 'Generic plans'
SET LOCAL plan_cache_mode = force_generic_plan;
EXPLAIN (ANALYZE, BUFFERS, TIMING OFF) EXECUTE mention_exists_literal(5000, 1);
EXPLAIN (ANALYZE, BUFFERS, TIMING OFF) EXECUTE mention_exists_parameter(5000, 1, 'user_mention');

SAVEPOINT deletion;
EXPLAIN (ANALYZE, BUFFERS, TIMING OFF) EXECUTE delete_mentions_literal(5000, ARRAY['user_1']);
ROLLBACK TO SAVEPOINT deletion;
EXPLAIN (ANALYZE, BUFFERS, TIMING OFF) EXECUTE delete_mentions_parameter(5000, 'user_mention', ARRAY['user_1']);
ROLLBACK TO SAVEPOINT deletion;
RELEASE SAVEPOINT deletion;

EXPLAIN (COSTS OFF) EXECUTE insert_mention_literal(1, 1, 'user_mention', 5000);

-- Expect 42P10: the generic plan cannot infer the partial unique index from $3.
DO $$
BEGIN
    EXECUTE 'EXPLAIN (COSTS OFF) EXECUTE insert_mention_parameter(1, 1, ''user_mention'', 5000)';
    RAISE EXCEPTION 'Parameterized conflict predicate unexpectedly matched the partial index';
EXCEPTION WHEN invalid_column_reference THEN
    RAISE NOTICE 'Expected SQLSTATE %: %', SQLSTATE, SQLERRM;
END;
$$;

DEALLOCATE ALL;
ROLLBACK;
