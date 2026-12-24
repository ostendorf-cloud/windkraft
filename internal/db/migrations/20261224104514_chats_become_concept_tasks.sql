-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- Every chat becomes a concept task, or messages of the one conversation when it
-- has no project (decisions/0010). No text is lost. The old tables and columns
-- stay for one release, so that the old server can read them until it stops, and
-- refuse writes, so that it cannot store a text nobody converts.
--
-- There is no Down: a converted task cannot be told apart once somebody worked
-- on it.

-- EXCLUSIVE also holds back SELECT ... FOR UPDATE, so a change of the old server
-- waits here before it locks a row. Reads go on. The order is the lock order of
-- the old server: the chat first.
LOCK TABLE initiatives, initiative_versions, initiative_version_projects, initiative_rounds,
    initiative_questions, initiative_messages, initiative_turns IN EXCLUSIVE MODE;

-- A version 7 UUID of a time. Comments are listed by id, so the id of a converted
-- text must carry its original time. n keeps the order within a millisecond.
-- +goose StatementBegin
CREATE FUNCTION pg_temp.uuid7_at(at timestamptz, n bigint) RETURNS uuid
LANGUAGE sql VOLATILE AS $$
    SELECT (lpad(to_hex(floor(extract(epoch FROM at) * 1000)::bigint), 12, '0')
            || '7' || lpad(to_hex((n >> 12) & 4095), 3, '0')
            || lpad(to_hex(32768 | (n & 4095)), 4, '0')
            || right(replace(gen_random_uuid()::text, '-', ''), 12))::uuid
$$;
-- +goose StatementEnd

-- The sections of a concept version that follow its text.
-- +goose StatementBegin
CREATE FUNCTION pg_temp.concept_sections(version_id uuid) RETURNS text
LANGUAGE sql STABLE AS $$
    SELECT concat_ws(E'\n\n',
        '## Acceptance criteria' || E'\n\n'
            || (SELECT string_agg('- ' || c, E'\n' ORDER BY o) FROM unnest(v.acceptance_criteria) WITH ORDINALITY AS t(c, o)),
        '## Out of scope' || E'\n\n'
            || (SELECT string_agg('- ' || c, E'\n' ORDER BY o) FROM unnest(v.out_of_scope) WITH ORDINALITY AS t(c, o)),
        '## Cost' || E'\n\n' || NULLIF(concat_ws(E'\n\n', NULLIF(v.cost_text, ''),
            'Limit: ' || trim_scale(v.cost_max_micros::numeric / 1000000)::text || ' USD'), ''),
        '## Projects' || E'\n\n'
            || (SELECT string_agg('- ' || p.name, E'\n' ORDER BY vp.id)
                FROM initiative_version_projects vp JOIN projects p ON p.id = vp.project_id
                WHERE vp.version_id = v.id))
    FROM initiative_versions v WHERE v.id = version_id
$$;
-- +goose StatementEnd

-- The chats, each with the project of its task. A chat without a project has
-- none: the first project of the latest concept that is not archived, else its
-- first one, else the project of the oldest task of the chat.
CREATE TEMPORARY TABLE chats ON COMMIT DROP AS
SELECT i.id, i.number, i.title, i.state, v.id AS latest_version_id,
       COALESCE(
           (SELECT vp.project_id FROM initiative_version_projects vp JOIN projects p ON p.id = vp.project_id
            WHERE vp.version_id = v.id ORDER BY p.archived, vp.id LIMIT 1),
           (SELECT t.project_id FROM tasks t WHERE t.initiative_id = i.id ORDER BY t.number LIMIT 1)) AS project_id
FROM initiatives i
LEFT JOIN initiative_versions v ON v.initiative_id = i.id AND v.version = i.current_version;

-- The server creates the built-in workflows at its start, after the migrations,
-- so an upgrade may not have the workflow Concept yet. The row holds the least a
-- document may hold. The server reads it as a row of an older release and writes
-- the name, the rules and the steps of its release over it.
INSERT INTO workflows (name, builtin, document)
SELECT 'Concept (added by the upgrade)', 'concept',
       '{"shape": 3, "steps": [{"key": "ready", "name": "Ready", "type": "queue", "outcomes": [{"key": "ready", "to": "done"}]}]}'::jsonb
WHERE EXISTS (SELECT 1 FROM chats WHERE project_id IS NOT NULL)
  AND NOT EXISTS (SELECT 1 FROM workflows WHERE builtin = 'concept');

-- Every text of every chat. Both targets read from it. rank, round and part
-- order the texts of one moment.
CREATE TEMPORARY TABLE chat_texts (
    chat_id   uuid        NOT NULL,
    at        timestamptz NOT NULL,
    rank      integer     NOT NULL,
    round     integer     NOT NULL DEFAULT 0,
    author_id uuid,
    kind      text        NOT NULL,
    step_name text,
    body      text        NOT NULL
) ON COMMIT DROP;

-- The idea.
INSERT INTO chat_texts (chat_id, at, rank, author_id, kind, body)
SELECT id, created_at, 0, created_by_user_id, 'comment', idea FROM initiatives;

-- The questions of a round.
INSERT INTO chat_texts (chat_id, at, rank, round, kind, step_name, body)
SELECT r.initiative_id, r.created_at, 10, r.number, 'result', 'Chat',
       'Questions, round ' || r.number || E'\n\n' || string_agg(concat_ws(E'\n\n',
           '### ' || q.title,
           NULLIF(q.body, ''),
           'Options:' || E'\n' || (SELECT string_agg('- ' || concat_ws(': ', o ->> 'label', NULLIF(o ->> 'description', '')), E'\n' ORDER BY n)
                                   FROM jsonb_array_elements(q.options) WITH ORDINALITY AS t(o, n)),
           'Recommended options: ' || NULLIF(array_to_string(q.recommended_options, ', '), ''),
           'Recommendation: ' || NULLIF(q.recommended, '')), E'\n\n' ORDER BY q.position)
FROM initiative_rounds r JOIN initiative_questions q ON q.round_id = r.id
GROUP BY r.id;

-- The answers of a round.
INSERT INTO chat_texts (chat_id, at, rank, round, author_id, kind, body)
SELECT r.initiative_id, r.answered_at, 20, r.number, r.answered_by_user_id, 'comment',
       concat_ws(E'\n\n',
           'Answers, round ' || r.number,
           CASE WHEN r.decide_all_open THEN 'Decide all open questions yourself.' END,
           string_agg(concat_ws(E'\n\n',
               '### ' || q.title,
               'Selected: ' || NULLIF(array_to_string(q.selected, ', '), ''),
               NULLIF(q.answer, ''),
               CASE WHEN q.decide_yourself THEN 'Decide yourself.' END), E'\n\n' ORDER BY q.position))
FROM initiative_rounds r JOIN initiative_questions q ON q.round_id = r.id
WHERE r.answered_at IS NOT NULL
GROUP BY r.id;

-- Every concept version but the one that becomes the description.
INSERT INTO chat_texts (chat_id, at, rank, round, author_id, kind, step_name, body)
SELECT v.initiative_id, v.created_at, 30, v.version, v.created_by_user_id,
       CASE WHEN v.created_by_user_id IS NULL THEN 'result' ELSE 'comment' END,
       CASE WHEN v.created_by_user_id IS NULL THEN 'Chat' END,
       concat_ws(E'\n\n', 'Concept version ' || v.version, v.concept, pg_temp.concept_sections(v.id))
FROM initiative_versions v
JOIN chats c ON c.id = v.initiative_id
WHERE c.project_id IS NULL OR v.id IS DISTINCT FROM c.latest_version_id;

-- A change request. The chat did not record who asked.
INSERT INTO chat_texts (chat_id, at, rank, round, kind, step_name, body)
SELECT r.initiative_id, COALESCE(r.change_requested_at, r.updated_at), 40, r.number, 'result', 'Chat',
       concat_ws(E'\n\n',
           'A person asked for changes' || COALESCE(' to version ' || v.version, '') || '. The chat did not record who.',
           r.change_request)
FROM initiative_rounds r
LEFT JOIN initiative_versions v ON v.id = r.version_id
WHERE r.change_request IS NOT NULL;

INSERT INTO chat_texts (chat_id, at, rank, author_id, kind, body)
SELECT initiative_id, created_at, 50, created_by_user_id, 'comment', body
FROM initiative_messages
ORDER BY write_order, created_at, id;

-- What the agent of a turn said, and why a turn failed.
INSERT INTO chat_texts (chat_id, at, rank, kind, step_name, body)
SELECT initiative_id, updated_at, 60, 'result', 'Chat', concat_ws(E'\n\n', NULLIF(comment, ''), 'A turn failed: ' || NULLIF(failure_detail, ''))
FROM initiative_turns
WHERE COALESCE(comment, '') <> '' OR COALESCE(failure_detail, '') <> '';

INSERT INTO chat_texts (chat_id, at, rank, kind, body)
SELECT i.id, i.approved_at, 70, 'system',
       u.github_login || ' approved version ' || i.approved_version || ' of the concept on '
           || to_char(i.approved_at AT TIME ZONE 'UTC', 'YYYY-MM-DD HH24:MI') || ' UTC. Hash: ' || encode(i.approved_sha256, 'hex')
FROM initiatives i JOIN users u ON u.id = i.approved_by_user_id;

INSERT INTO chat_texts (chat_id, at, rank, kind, step_name, body)
SELECT id, updated_at, 80, 'result', 'Chat', 'Working state' || E'\n\n' || working_state
FROM initiatives WHERE working_state <> '';

-- The conversion itself.
INSERT INTO chat_texts (chat_id, at, rank, kind, body)
SELECT c.id, now(), 90, 'system', concat_ws(E'\n\n',
           'The upgrade converted chat ' || c.number || ', which was in the state ' || c.state || '.',
           'Projects of the concept: ' || (SELECT string_agg(p.name, ', ' ORDER BY vp.id)
                                           FROM initiative_version_projects vp JOIN projects p ON p.id = vp.project_id
                                           WHERE vp.version_id = c.latest_version_id),
           'Tasks of the chat: ' || (SELECT string_agg(t.number::text, ', ' ORDER BY t.number)
                                     FROM tasks t WHERE t.initiative_id = c.id))
FROM chats c;

-- The concept tasks, numbered in the order of the chats. A task has the id of its chat.
-- +goose StatementBegin
DO $$
DECLARE
    chat record;
    sections text;
    task_text text;
BEGIN
    FOR chat IN
        SELECT i.*, c.project_id, c.latest_version_id, v.concept
        FROM chats c
        JOIN initiatives i ON i.id = c.id
        LEFT JOIN initiative_versions v ON v.id = c.latest_version_id
        WHERE c.project_id IS NOT NULL
        ORDER BY i.number
    LOOP
        sections := pg_temp.concept_sections(chat.latest_version_id);
        task_text := concat_ws(E'\n\n', chat.concept, sections);
        IF chat.concept IS NULL THEN
            task_text := chat.idea;
        ELSIF char_length(task_text) > 100000 THEN
            task_text := chat.concept;
            INSERT INTO chat_texts (chat_id, at, rank, kind, step_name, body)
            VALUES (chat.id, now(), 85, 'result', 'Chat', sections);
        END IF;

        INSERT INTO tasks (id, project_id, title, description, priority, state, entry_step_key, created_by,
                           created_by_user_id, ask_level, workflow_id, state_changed_at, done_acknowledged_at,
                           created_at, updated_at)
        SELECT chat.id, chat.project_id, chat.title, task_text, 'normal',
               CASE WHEN chat.state IN ('asking', 'concept_ready') THEN 'backlog'
                    WHEN chat.state IN ('failed', 'canceled') THEN 'canceled'
                    ELSE 'done' END,
               CASE chat.state WHEN 'asking' THEN 'research' WHEN 'concept_ready' THEN 'concept_approval' END,
               'user', chat.created_by_user_id, p.default_ask_level,
               (SELECT id FROM workflows WHERE builtin = 'concept'), chat.state_changed_at,
               CASE WHEN chat.state IN ('approved', 'building', 'waiting_for_owner', 'live') THEN now() END,
               chat.created_at, chat.updated_at
        FROM projects p WHERE p.id = chat.project_id;
    END LOOP;
END
$$;
-- +goose StatementEnd

INSERT INTO task_stays (task_id, state, started_at)
SELECT t.id, t.state, now() FROM tasks t JOIN chats c ON c.id = t.id WHERE t.state = 'backlog';

-- The texts, in their order in time. A text over the limit of a comment or a
-- message continues in the next one. A chat without a project has its texts in
-- the conversation, under a line that names it. They write no event, so they
-- wake no turn.
-- +goose StatementBegin
DO $$
DECLARE
    text_row record;
    heading text;
    room integer;
    part integer;
    n bigint := 0;
    last_ms bigint := -1;
    ms bigint;
BEGIN
    FOR text_row IN
        SELECT t.*, c.project_id, 'From the chat "' || c.title || '" (chat ' || c.number || ')' AS from_line
        FROM chat_texts t JOIN chats c ON c.id = t.chat_id
        ORDER BY t.at, c.number, t.rank, t.round, t.ctid
    LOOP
        heading := CASE WHEN text_row.project_id IS NULL THEN text_row.from_line || E'\n' ELSE '' END;
        room := 100000 - char_length(heading);
        ms := floor(extract(epoch FROM text_row.at) * 1000)::bigint;
        FOR part IN 0 .. (GREATEST(char_length(text_row.body), 1) - 1) / room LOOP
            IF ms = last_ms THEN
                n := n + 1;
            ELSE
                n := 0;
                last_ms := ms;
            END IF;
            IF text_row.project_id IS NULL THEN
                INSERT INTO orchestrator_messages (id, author, user_id, body, created_at, updated_at)
                VALUES (pg_temp.uuid7_at(text_row.at, n),
                        CASE WHEN text_row.author_id IS NULL THEN 'orchestrator' ELSE 'person' END, text_row.author_id,
                        heading || substr(text_row.body, part * room + 1, room), text_row.at, text_row.at);
            ELSE
                INSERT INTO comments (id, task_id, kind, user_id, step_name, body, created_at, updated_at)
                VALUES (pg_temp.uuid7_at(text_row.at, n), text_row.chat_id, text_row.kind,
                        CASE WHEN text_row.kind = 'comment' THEN text_row.author_id END, text_row.step_name,
                        substr(text_row.body, part * room + 1, room), text_row.at, text_row.at);
            END IF;
        END LOOP;
    END LOOP;
END
$$;
-- +goose StatementEnd

-- The tasks of a chat point at its concept task. A parent a task has stays.
UPDATE tasks t SET parent_task_id = t.initiative_id, updated_at = now()
FROM chats c
WHERE c.id = t.initiative_id AND c.project_id IS NOT NULL AND t.parent_task_id IS NULL;

UPDATE initiative_turns SET state = 'failed', failure_detail = 'The upgrade converted the chat.', updated_at = now()
WHERE state IN ('pending', 'running');

-- +goose StatementBegin
CREATE FUNCTION initiatives_are_read_only() RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'the upgrade converted the chats, % takes no more writes', TG_TABLE_NAME
        USING ERRCODE = 'read_only_sql_transaction';
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER initiatives_read_only BEFORE INSERT OR UPDATE ON initiatives
    FOR EACH STATEMENT EXECUTE FUNCTION initiatives_are_read_only();
CREATE TRIGGER initiative_versions_read_only BEFORE INSERT OR UPDATE ON initiative_versions
    FOR EACH STATEMENT EXECUTE FUNCTION initiatives_are_read_only();
CREATE TRIGGER initiative_version_projects_read_only BEFORE INSERT OR UPDATE ON initiative_version_projects
    FOR EACH STATEMENT EXECUTE FUNCTION initiatives_are_read_only();
CREATE TRIGGER initiative_rounds_read_only BEFORE INSERT OR UPDATE ON initiative_rounds
    FOR EACH STATEMENT EXECUTE FUNCTION initiatives_are_read_only();
CREATE TRIGGER initiative_questions_read_only BEFORE INSERT OR UPDATE ON initiative_questions
    FOR EACH STATEMENT EXECUTE FUNCTION initiatives_are_read_only();
CREATE TRIGGER initiative_messages_read_only BEFORE INSERT OR UPDATE ON initiative_messages
    FOR EACH STATEMENT EXECUTE FUNCTION initiatives_are_read_only();

