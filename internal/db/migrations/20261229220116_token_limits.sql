-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
ALTER TABLE settings
    ADD COLUMN command_output_chars integer,
    ADD COLUMN run_warning_tokens bigint,
    ADD COLUMN run_stop_tokens bigint,
    ADD COLUMN task_limit_tokens bigint,
    ADD CONSTRAINT settings_token_limits CHECK (
        (command_output_chars = 0 OR command_output_chars BETWEEN 4000 AND 128000) AND
        (run_warning_tokens >= 0) AND
        (run_stop_tokens >= 0) AND
        (task_limit_tokens >= 0) AND
        (run_warning_tokens = 0 OR run_stop_tokens = 0 OR run_warning_tokens < run_stop_tokens)
    ) NOT VALID;
ALTER TABLE settings VALIDATE CONSTRAINT settings_token_limits;

ALTER TABLE tasks
    ADD COLUMN limit_tokens bigint,
    ADD CONSTRAINT tasks_token_limits CHECK (
        (limit_tokens >= 0)
    ) NOT VALID;
ALTER TABLE tasks VALIDATE CONSTRAINT tasks_token_limits;

ALTER TABLE runs
    ADD COLUMN command_output_chars integer,
    ADD COLUMN run_warning_tokens bigint,
    ADD COLUMN run_stop_tokens bigint,
    ADD COLUMN task_limit_tokens bigint,
    ADD COLUMN usage_enabled boolean,
    ADD COLUMN warning_tokens_used bigint,
    ADD COLUMN stopped_by_token_limit boolean NOT NULL DEFAULT false,
    ADD CONSTRAINT runs_token_limits CHECK (
        (command_output_chars = 0 OR command_output_chars BETWEEN 4000 AND 128000) AND
        (run_warning_tokens >= 0) AND
        (run_stop_tokens >= 0) AND
        (task_limit_tokens >= 0) AND
        (warning_tokens_used >= 0) AND
        (run_warning_tokens = 0 OR run_stop_tokens = 0 OR run_warning_tokens < run_stop_tokens)
    ) NOT VALID;
ALTER TABLE runs VALIDATE CONSTRAINT runs_token_limits;

-- +goose Down
ALTER TABLE settings
    DROP COLUMN command_output_chars,
    DROP COLUMN run_warning_tokens,
    DROP COLUMN run_stop_tokens,
    DROP COLUMN task_limit_tokens;
ALTER TABLE tasks
    DROP COLUMN limit_tokens;
ALTER TABLE runs
    DROP COLUMN command_output_chars,
    DROP COLUMN run_warning_tokens,
    DROP COLUMN run_stop_tokens,
    DROP COLUMN task_limit_tokens,
    DROP COLUMN usage_enabled,
    DROP COLUMN warning_tokens_used,
    DROP COLUMN stopped_by_token_limit;
