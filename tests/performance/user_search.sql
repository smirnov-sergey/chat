\set ON_ERROR_STOP on
\timing off

BEGIN;
CREATE SCHEMA chat_user_search_perf;
SET LOCAL search_path = chat_user_search_perf, pg_catalog;

CREATE TABLE users (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    username TEXT COLLATE "C" NOT NULL UNIQUE,
    name TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    password_hash TEXT,
    photo TEXT,
    CONSTRAINT users_username_format CHECK (username ~ '^[a-z0-9_]{3,32}$'),
    CONSTRAINT users_name_length CHECK (char_length(name) BETWEEN 1 AND 80),
    CONSTRAINT users_password_hash_not_empty CHECK (password_hash <> ''),
    CONSTRAINT users_photo_not_empty CHECK (photo <> '')
);

-- Populate the same username index as the application, with several prefix frequencies.
INSERT INTO users (username, name, created_at, updated_at, password_hash)
SELECT CASE WHEN n % 10000 = 0 THEN 'rare_'
            WHEN n % 10 = 0 THEN 'aaa_'
            ELSE 'user_' END || lpad(n::text, 7, '0'),
       'User ' || n, now(), now(), repeat(md5(n::text), 3)
FROM generate_series(1, 1000000) AS n;

ANALYZE users;

SELECT version();
SELECT count(*) AS users FROM users;

PREPARE search_users(TEXT, BIGINT) AS
SELECT id, username, name
FROM users
WHERE username LIKE $1
  AND id <> $2
ORDER BY username
LIMIT 10;

-- Compare plans specialized for the supplied prefix with generic prepared plans.
SELECT format('SET LOCAL plan_cache_mode = %s; SELECT %L AS scenario; EXPLAIN (ANALYZE, BUFFERS, TIMING OFF) EXECUTE search_users(%L, 1);',
              modes.mode, modes.mode || ' / ' || terms.label, terms.pattern)
FROM (VALUES (1, 'force_custom_plan'), (2, 'force_generic_plan')) AS modes(position, mode)
CROSS JOIN (VALUES (1, 'common prefix', 'user\_%'),
                   (2, 'rare prefix', 'rare\_%'),
                   (3, 'one match near end of index', 'user\_0999999%'),
                   (4, 'absent prefix', 'zzz%')) AS terms(position, label, pattern)
ORDER BY modes.position, terms.position
\gexec

DEALLOCATE search_users;
ROLLBACK;
