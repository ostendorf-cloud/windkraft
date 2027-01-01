-- SPDX-License-Identifier: Elastic-2.0

-- The invented demo data of a test instance. Loaded by `server demo-data` in one transaction, into
-- an empty database. Everything is fixed: no randomness, and every time is relative to now().
--
-- The ids are made by pg_temp.u(n): the same n gives the same id. The ranges are only for reading:
--   users 1xx, projects 2xx (priority groups 25x), tasks 3xx, runners 4xx, sessions 5xx, runs 6xx,
--   human requests 8xx, checks 9xx, hosts 10xx, sources and incoming items 11xx,
--   messages 12xx, opinion rounds 13xx, turns, questions and log entries of the orchestrator 14xx, usage reviews 15xx,
--   decision records 16xx, computers that report usage 17xx.
-- Logins have an underscore, which GitHub does not allow, so no real account can be one of them.
-- Addresses use example.com.
-- Session recordings are files, not rows: the run pages show their empty state.
-- A table that stays empty on purpose: login_attempts and web_sessions (they belong to people who
-- sign in), run_recordings (files), goose_db_version (the migrations).

CREATE FUNCTION pg_temp.u(n integer) RETURNS uuid LANGUAGE sql IMMUTABLE AS
$$ SELECT ('0193d000-0000-7000-8000-' || lpad(n::text, 12, '0'))::uuid $$;

CREATE FUNCTION pg_temp.ago(minutes integer) RETURNS timestamptz LANGUAGE sql STABLE AS
$$ SELECT now() - make_interval(mins => minutes) $$;

CREATE FUNCTION pg_temp.ahead(minutes integer) RETURNS timestamptz LANGUAGE sql STABLE AS
$$ SELECT now() + make_interval(mins => minutes) $$;

CREATE FUNCTION pg_temp.hash(label text) RETURNS bytea LANGUAGE sql IMMUTABLE AS
$$ SELECT sha256(convert_to(label, 'UTF8')) $$;

-- The built-in workflows exist: `server demo-data` creates them first, like
-- `server serve` does.

-- People ---------------------------------------------------------------------------------------

INSERT INTO users (id, github_id, github_login, name, avatar_url, created_at, updated_at) VALUES
(pg_temp.u(101), -101, 'demo_anna', 'Anna Keller', '', pg_temp.ago(60*24*40), pg_temp.ago(60*24*2)),
(pg_temp.u(102), -102, 'demo_ben', 'Ben Okafor', '', pg_temp.ago(60*24*38), pg_temp.ago(60*24*5)),
(pg_temp.u(103), -103, 'demo_clara', 'Clara Weiß', '', pg_temp.ago(60*24*20), pg_temp.ago(60*24*1)),
(pg_temp.u(104), -104, 'demo_li', NULL, '', pg_temp.ago(60*24*3), pg_temp.ago(60*24*3));

INSERT INTO api_tokens (id, user_id, name, token_hash, expires_at, last_used_at, created_at, updated_at) VALUES
(pg_temp.u(111), pg_temp.u(101), 'Laptop of Anna', pg_temp.hash('demo api token 1'), pg_temp.ahead(60*24*60), pg_temp.ago(120), pg_temp.ago(60*24*30), pg_temp.ago(120)),
(pg_temp.u(112), pg_temp.u(101), 'CI bot, expired', pg_temp.hash('demo api token 2'), pg_temp.ago(60*24*2), pg_temp.ago(60*24*9), pg_temp.ago(60*24*35), pg_temp.ago(60*24*9)),
(pg_temp.u(113), pg_temp.u(102), 'Never used', pg_temp.hash('demo api token 3'), NULL, NULL, pg_temp.ago(60*24*4), pg_temp.ago(60*24*4));

INSERT INTO user_webhooks (user_id, url, secret, enabled) VALUES
(pg_temp.u(101), 'https://hooks.example.com/windkraft', 'demo-webhook-secret-not-real', true);

INSERT INTO push_subscriptions (id, user_id, endpoint, p256dh, auth, locale) VALUES
(pg_temp.u(121), pg_temp.u(101), 'https://push.example.com/send/demo-1', 'BDemoKeyNotReal1', 'demoauth1', 'en'),
(pg_temp.u(122), pg_temp.u(101), 'https://push.example.com/send/demo-2', 'BDemoKeyNotReal2', 'demoauth2', 'de-DE');

-- Accounts, budgets and the pause of a limit -------------------------------------------------------

INSERT INTO provider_accounts (name, family, billing, extra_usage, reserve_percent, public_projects) VALUES
('team-anthropic', 'anthropic', 'subscription', true, 20, true),
('team-openai', 'openai', 'api', false, 10, true),
('second-anthropic', 'anthropic', 'subscription', false, 20, false),
('second-openai', 'openai', 'subscription', false, 20, false),
('google-lab', 'google', 'unknown', false, 35, false),
('local-models', 'other', 'unknown', false, 0, true);

-- The limits the runners read: windows with a reset time, one per model, and one that could not be read.
INSERT INTO provider_account_limits (account_id, "window", left_percent, resets_at, observed_at, unavailable)
SELECT a.id, l.w, l.left_percent, l.resets_at, l.observed_at, l.unavailable
FROM (VALUES
('team-anthropic', 'week', 81, pg_temp.ahead(60*50), pg_temp.ago(1), NULL),
('team-anthropic', 'model:opus', 42, pg_temp.ahead(60*50), pg_temp.ago(1), NULL),
('team-openai', 'five_hour', NULL, NULL, pg_temp.ago(20), 'api_key'),
('google-lab', 'five_hour', 8, pg_temp.ahead(95), pg_temp.ago(15), NULL),
('google-lab', 'week', NULL, NULL, pg_temp.ago(15), 'not_reported'),
('second-openai', 'week', 22, pg_temp.ahead(60*70), pg_temp.ago(3), NULL),
('second-openai', 'five_hour', 55, pg_temp.ahead(140), pg_temp.ago(3), NULL)
) AS l(account, w, left_percent, resets_at, observed_at, unavailable)
JOIN provider_accounts a ON a.name = l.account;

INSERT INTO account_budgets (account, monthly_cost_micros, daily_cost_micros) VALUES
('team-anthropic', 150000000, 12000000),
('team-openai', NULL, 4000000);

INSERT INTO limit_pauses (account, agent_type, paused_until) VALUES
('google-lab', 'antigravity', pg_temp.ahead(95));

-- Runners and hosts ----------------------------------------------------------------------------------

INSERT INTO runners (id, name, enabled, token_hash, last_seen_at, version, agent_types, problems, read_access, refused_reason, refused_until, created_at) VALUES
(pg_temp.u(401), 'runner-berlin', true, pg_temp.hash('demo runner 1'), pg_temp.ago(0), '0.7.1', '{claude,codex}', '{}', true, NULL, NULL, pg_temp.ago(60*24*30)),
(pg_temp.u(402), 'runner-offline', true, pg_temp.hash('demo runner 2'), pg_temp.ago(60*24*3), '0.7.0', '{codex}', '{"gh is not signed in on this host"}', true, NULL, NULL, pg_temp.ago(60*24*28)),
(pg_temp.u(403), 'runner-refused', true, pg_temp.hash('demo runner 3'), pg_temp.ago(4), '0.7.1', '{claude}', '{"git is older than 2.40","the work directory is on a full disk"}', true, 'preflight', pg_temp.ahead(25), pg_temp.ago(60*24*12)),
(pg_temp.u(404), 'runner-signed-out', true, pg_temp.hash('demo runner 4'), pg_temp.ago(1), '0.7.1', '{antigravity,opencode}', '{}', true, NULL, NULL, pg_temp.ago(60*24*9)),
(pg_temp.u(405), 'runner-disabled-with-a-very-long-name-that-fills-the-field', false, pg_temp.hash('demo runner 5'), pg_temp.ago(60*24*14), '0.6.2', '{opencode}', '{}', false, NULL, NULL, pg_temp.ago(60*24*60));

-- The offline runner was reported as not connected, so the Overview names it.
UPDATE runners SET disconnected_since = last_seen_at, disconnected_reported_at = last_seen_at + interval '10 minutes',
    disconnected_audience = 'person'
WHERE id = pg_temp.u(402);

-- A runner right after the setup of its host: nobody is signed in yet, and Codex has no account.
INSERT INTO runners (id, name, enabled, token_hash, last_seen_at, version, agent_types, problems, read_access, created_at) VALUES
(pg_temp.u(407), 'runner-new', true, pg_temp.hash('demo runner 7'), pg_temp.ago(0), '0.7.1', '{claude,codex}', '{}', true, pg_temp.ago(20));

-- A runner whose host cannot prepare a run: it takes no work until its own check passes.
INSERT INTO runners (id, name, enabled, token_hash, last_seen_at, version, agent_types, problems, read_access, created_at, not_ready_cause, not_ready_reason, not_ready_since, not_ready_repository_url) VALUES
(pg_temp.u(406), 'runner-not-ready', true, pg_temp.hash('demo runner 6'), pg_temp.ago(0), '0.7.1', '{claude}', '{}', true, pg_temp.ago(60*24*8), 'login',
 E'git fetch failed: fatal: could not read Username for ''https://github.com'': terminal prompts disabled', pg_temp.ago(35), 'https://github.com/example-org/shop-frontend');

-- What the runners run on. The host of the runner without a sign-in, mac-mini, is no Linux.
UPDATE runners SET platform = 'linux' WHERE id IN (pg_temp.u(401), pg_temp.u(407));
UPDATE runners SET platform = 'kubernetes' WHERE id = pg_temp.u(402);
UPDATE runners SET platform = 'wsl' WHERE id = pg_temp.u(403);

-- The box agents run in. The disabled runner is of an earlier release and says nothing.
UPDATE runners SET boundary_state = 'active' WHERE id IN (pg_temp.u(401), pg_temp.u(402), pg_temp.u(403), pg_temp.u(407), pg_temp.u(406));
UPDATE runners SET boundary_state = 'unavailable', boundary_reason = 'bubblewrap (bwrap) is not installed: install the package bubblewrap' WHERE id = pg_temp.u(404);

INSERT INTO runner_capacities (runner_id, agent_type, slots, account, sign_in_state, sign_in_kind, sign_in_ends_at, sign_in_reason, sign_in_checked_at) VALUES
(pg_temp.u(401), 'claude', 3, 'team-anthropic', 'signed_in', 'subscription', pg_temp.ahead(60*24*20), NULL, pg_temp.ago(5)),
(pg_temp.u(401), 'codex', 2, 'team-openai', 'signed_in', 'api_key', NULL, NULL, pg_temp.ago(5)),
(pg_temp.u(402), 'codex', 1, 'team-openai', 'unknown', NULL, NULL, NULL, NULL),
(pg_temp.u(403), 'claude', 2, 'team-anthropic', 'signed_in', 'subscription', pg_temp.ahead(60*24*3), NULL, pg_temp.ago(30)),
-- A program without an account starts no run.
(pg_temp.u(403), 'codex', 1, NULL, 'unknown', NULL, NULL, NULL, NULL),
(pg_temp.u(404), 'antigravity', 2, 'google-lab', 'signed_out', 'subscription', pg_temp.ago(60*24), 'expired', pg_temp.ago(2)),
(pg_temp.u(404), 'opencode', 1, 'local-models', 'signed_in', 'api_key', NULL, NULL, pg_temp.ago(2)),
(pg_temp.u(405), 'opencode', 0, 'local-models', 'unknown', NULL, NULL, NULL, NULL),
(pg_temp.u(406), 'claude', 2, 'team-anthropic', 'signed_in', 'subscription', pg_temp.ahead(60*24*20), NULL, pg_temp.ago(5)),
(pg_temp.u(407), 'claude', 1, 'team-anthropic', 'signed_out', NULL, NULL, NULL, pg_temp.ago(1)),
(pg_temp.u(407), 'codex', 1, NULL, 'signed_out', NULL, NULL, NULL, pg_temp.ago(1));

-- A second account of Claude Code and of Codex on one runner, each with a login of its own. The one of
-- Codex is not signed in yet.
INSERT INTO runner_capacities (runner_id, agent_type, slots, account, login, sign_in_state, sign_in_kind, sign_in_ends_at, sign_in_reason, sign_in_checked_at) VALUES
(pg_temp.u(401), 'claude', 1, 'second-anthropic', 'second-anthropic', 'signed_in', 'subscription', pg_temp.ahead(60*24*40), NULL, pg_temp.ago(5)),
(pg_temp.u(401), 'codex', 1, 'second-openai', 'second-openai', 'signed_out', NULL, NULL, 'not_signed_in', pg_temp.ago(5));

INSERT INTO runner_samples (runner_id, sampled_at, cpu_percent, memory_used_bytes, memory_total_bytes, disk_used_bytes, disk_total_bytes, uptime_seconds)
SELECT pg_temp.u(r.id), pg_temp.ago(s.n * 5), r.cpu + (s.n % 7) * 4, r.mem + (s.n % 24) * 20000000, 17179869184, r.disk + s.n * 5000000, 214748364800, r.up - s.n * 300
FROM (VALUES (401, 22.0::real, 6100000000::bigint, 91000000000::bigint, 1800000::bigint),
             (403, 71.5::real, 14800000000::bigint, 201000000000::bigint, 90000::bigint),
             (404, 3.0::real, 2200000000::bigint, 40000000000::bigint, 5000000::bigint)) AS r(id, cpu, mem, disk, up)
CROSS JOIN generate_series(0, 287) AS s(n);

-- The machine of a host runs the service that its command installed. No machine is connected to the
-- demo. One host waits for its machine with a command that is still valid.
INSERT INTO hosts (id, name, runner_id, service_version, last_seen_at) VALUES
(pg_temp.u(1001), 'build-01', pg_temp.u(401), '0.10.0', pg_temp.ago(2)),
(pg_temp.u(1002), 'build-02-new', NULL, '0.10.0', pg_temp.ago(48)),
(pg_temp.u(1003), 'mac-mini', pg_temp.u(404), '0.10.0', pg_temp.ago(1)),
(pg_temp.u(1004), 'edge-ipv6', NULL, '0.10.0', pg_temp.ago(60*24*6)),
(pg_temp.u(1005), 'build-03', pg_temp.u(407), '0.10.0', pg_temp.ago(14)),
(pg_temp.u(1011), 'pc-at-home', NULL, '0.10.0', pg_temp.ago(60*5)),
(pg_temp.u(1012), 'hetzner-new', NULL, NULL, NULL);
INSERT INTO host_enrollments (host_id, token_hash, expires_at) VALUES
(pg_temp.u(1012), pg_temp.hash('demo host command 1'), now() + interval '45 minutes');

-- A rented server that is deleted again. A live one would make a server with a Hetzner token look for it.
INSERT INTO rentals (id, name, server_type, location, hours, priority, slots, state, created_by, price_hourly, price_monthly,
  currency, firewall_id, server_id, ends_at, server_created_at, server_deleted_at, ended_at, created_at) VALUES
(pg_temp.u(1021), 'burst-1', 'cpx62', 'fsn1', 4, -10, '[{"agent_type":"claude","slots":4}]', 'ended', pg_temp.u(101), 0.1, 50,
  'EUR', 1, 1, pg_temp.ago(60*20), pg_temp.ago(60*24), pg_temp.ago(60*20 - 6), pg_temp.ago(60*20 - 7), pg_temp.ago(60*24 + 2));

INSERT INTO host_operations (host_id, kind, state, steps, started_by, started_at, ended_at) VALUES
(pg_temp.u(1005), 'setup', 'succeeded', '[
 {"key":"connect","state":"succeeded","message":"The machine is connected.","started_at":null,"ended_at":null},
 {"key":"sign-in","state":"succeeded","message":"Choose the account of each agent and sign in on the page Hosts, in the section Accounts and sign-in of this host. A signed-out agent gets no run, and neither does one without an account. The commands to sign in on the host, as the user windkraft:\nclaude: sudo -u windkraft -i claude auth login\ncodex: sudo -u windkraft -i codex login --device-auth","started_at":null,"ended_at":null}]'::jsonb, pg_temp.u(101), pg_temp.ago(20), pg_temp.ago(14));

-- The stored GitHub login. The secrets are no ciphertexts of any key, so nothing can be sent.
UPDATE runner_login SET version = 4, git_name = 'Windkraft Demo Bot', git_email = 'demo_bot@example.com',
    gh_token_ciphertext = pg_temp.hash('demo gh token'), signing_key_ciphertext = pg_temp.hash('demo signing key'),
    signing_public_key = 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAADemoSigningKeyNotReal windkraft',
    plugins = '[{"marketplace":"example-org/skills","plugin":"example@skills","ref":"v1.0.0"}]'::jsonb,
    git_name_version = 1, git_email_version = 1, plugins_version = 2, signing_key_version = 3, gh_token_version = 4,
    updated_at = pg_temp.ago(60*2);
-- build-01 has the current login, mac-mini one that is out of date, the other hosts none.
UPDATE hosts SET login_version = 4, has_login = true WHERE id = pg_temp.u(1001);
UPDATE hosts SET login_version = 2, has_login = true WHERE id = pg_temp.u(1003);

INSERT INTO host_operations (host_id, kind, state, steps, started_by, started_at, ended_at) VALUES
(pg_temp.u(1001), 'check', 'succeeded', '[
 {"key":"connect","state":"succeeded","message":"The machine is connected.","started_at":null,"ended_at":null},
 {"key":"privileges","state":"succeeded","message":"The service on the machine runs as root.","started_at":null,"ended_at":null},
 {"key":"os","state":"succeeded","message":"Debian GNU/Linux 13.","started_at":null,"ended_at":null},
 {"key":"arch","state":"succeeded","message":"x86_64.","started_at":null,"ended_at":null},
 {"key":"systemd","state":"succeeded","message":"systemd is running.","started_at":null,"ended_at":null},
 {"key":"disk","state":"succeeded","message":"182 GiB are free.","started_at":null,"ended_at":null}]'::jsonb, pg_temp.u(101), pg_temp.ago(60*24*2), pg_temp.ago(60*24*2 - 1)),
(pg_temp.u(1002), 'check', 'failed', '[
 {"key":"connect","state":"failed","message":"The machine is not connected.","started_at":null,"ended_at":null},
 {"key":"privileges","state":"skipped","message":"","started_at":null,"ended_at":null},
 {"key":"os","state":"skipped","message":"","started_at":null,"ended_at":null},
 {"key":"arch","state":"skipped","message":"","started_at":null,"ended_at":null},
 {"key":"systemd","state":"skipped","message":"","started_at":null,"ended_at":null},
 {"key":"disk","state":"skipped","message":"","started_at":null,"ended_at":null}]'::jsonb, pg_temp.u(102), pg_temp.ago(50), pg_temp.ago(49)),
(pg_temp.u(1003), 'check', 'running', '[
 {"key":"connect","state":"succeeded","message":"The machine is connected.","started_at":null,"ended_at":null},
 {"key":"privileges","state":"running","message":"","started_at":null,"ended_at":null},
 {"key":"os","state":"pending","message":"","started_at":null,"ended_at":null},
 {"key":"arch","state":"pending","message":"","started_at":null,"ended_at":null},
 {"key":"systemd","state":"pending","message":"","started_at":null,"ended_at":null},
 {"key":"disk","state":"pending","message":"","started_at":null,"ended_at":null}]'::jsonb, pg_temp.u(103), pg_temp.ago(1), NULL),
(pg_temp.u(1004), 'check', 'failed', '[
 {"key":"connect","state":"succeeded","message":"The machine is connected.","started_at":null,"ended_at":null},
 {"key":"privileges","state":"succeeded","message":"The service on the machine runs as root.","started_at":null,"ended_at":null},
 {"key":"os","state":"succeeded","message":"Ubuntu 24.04.","started_at":null,"ended_at":null},
 {"key":"arch","state":"succeeded","message":"aarch64.","started_at":null,"ended_at":null},
 {"key":"systemd","state":"failed","message":"systemd does not run on this host. The setup needs it: use a host that boots with systemd.","started_at":null,"ended_at":null},
 {"key":"disk","state":"skipped","message":"","started_at":null,"ended_at":null}]'::jsonb, NULL, pg_temp.ago(60*24*6), pg_temp.ago(60*24*6 - 1));
INSERT INTO host_operations (host_id, kind, state, steps, started_by, started_at, ended_at) VALUES
(pg_temp.u(1001), 'check', 'failed', '[
 {"key":"connect","state":"failed","message":"The machine is not connected.","started_at":null,"ended_at":null}]'::jsonb, pg_temp.u(101), pg_temp.ago(60*24*20), pg_temp.ago(60*24*20 - 1));
INSERT INTO host_operations (host_id, kind, state, steps, started_by, started_at, ended_at) VALUES
(pg_temp.u(1001), 'setup', 'succeeded', '[
 {"key":"connect","state":"succeeded","message":"The machine is connected.","started_at":null,"ended_at":null},
 {"key":"privileges","state":"succeeded","message":"The service on the machine runs as root.","started_at":null,"ended_at":null},
 {"key":"os","state":"succeeded","message":"Debian GNU/Linux 13.","started_at":null,"ended_at":null},
 {"key":"arch","state":"succeeded","message":"x86_64.","started_at":null,"ended_at":null},
 {"key":"systemd","state":"succeeded","message":"systemd is running.","started_at":null,"ended_at":null},
 {"key":"disk","state":"succeeded","message":"182 GiB are free.","started_at":null,"ended_at":null},
 {"key":"user","state":"succeeded","message":"The user windkraft and its directories are in place (already done).","started_at":null,"ended_at":null},
 {"key":"apt-repositories","state":"succeeded","message":"The apt repositories claude-code are set up with their pinned keys (already done).","started_at":null,"ended_at":null},
 {"key":"packages","state":"succeeded","message":"The packages are installed.","started_at":null,"ended_at":null},
 {"key":"security-updates","state":"succeeded","message":"Security updates are installed every day, without an automatic reboot (already done). A reboot is pending: restart the host when no run is active.","started_at":null,"ended_at":null},
 {"key":"firewall","state":"succeeded","message":"Incoming traffic to services of the host is dropped except SSH on port 22, ICMP, DHCP and answers to own connections. Forwarded traffic, such as published container ports, is not filtered (already done).","started_at":null,"ended_at":null},
 {"key":"ssh","state":"succeeded","message":"Password login and root login stay as they are: Windkraft found no SSH key that gives you a way in. It looked at root (no key). Password login is on and PermitRootLogin is yes. To close them, add your key to ~/.ssh/authorized_keys of root or of an account that can use sudo, then run Set up again.","started_at":null,"ended_at":null},
 {"key":"uv","state":"succeeded","message":"uv 0.14.0 is installed, owned by root (already done).","started_at":null,"ended_at":null},
 {"key":"mise","state":"succeeded","message":"mise v2026.12.16 is installed, owned by root (already done).","started_at":null,"ended_at":null},
 {"key":"gh","state":"succeeded","message":"gh v2.108.0 is installed, owned by root (already done).","started_at":null,"ended_at":null},
 {"key":"agents","state":"succeeded","message":"Codex and Antigravity were not chosen.","started_at":null,"ended_at":null},
 {"key":"runner-binary","state":"succeeded","message":"The runner is installed.","started_at":null,"ended_at":null},
 {"key":"register","state":"succeeded","message":"The runner is registered and configured (already done).","started_at":null,"ended_at":null},
 {"key":"logins","state":"succeeded","message":"The logins are written.","started_at":null,"ended_at":null},
 {"key":"plugins","state":"succeeded","message":"No plugins were named, so none are installed.","started_at":null,"ended_at":null},
 {"key":"service","state":"succeeded","message":"The services are set up.","started_at":null,"ended_at":null},
 {"key":"runner-check","state":"succeeded","message":"The runner service is running (already done).","started_at":null,"ended_at":null},
 {"key":"sign-in","state":"succeeded","message":"Sign in to each agent on the host, as the user windkraft. A signed-out agent gets no run, and neither does one without an account on the page Providers.\nclaude: sudo -u windkraft -i claude auth login","started_at":null,"ended_at":null}]'::jsonb, pg_temp.u(101), pg_temp.ago(60*24*1), pg_temp.ago(60*24*1 - 6));

-- Projects -----------------------------------------------------------------------------------------------

INSERT INTO projects (id, name, repository_url, workflow_id, archived, default_ask_level, private, default_branch, created_at) VALUES
(pg_temp.u(201), 'Demo API', 'https://github.com/example-org/demo-api', (SELECT id FROM workflows WHERE name = 'Default'), false, 'everything', false, 'main', pg_temp.ago(60*24*30)),
(pg_temp.u(202), 'Shop frontend', 'git@github.com:example-org/shop-frontend.git', (SELECT id FROM workflows WHERE name = 'Wait for merge'), false, 'owner_decisions', true, 'develop', pg_temp.ago(60*24*25)),
(pg_temp.u(203), 'Überwachung & Straßenkarte', 'https://github.com/example-org/ueberwachung', (SELECT id FROM workflows WHERE name = 'Default'), false, 'everything', false, 'main', pg_temp.ago(60*24*14)),
(pg_temp.u(204), 'Legacy importer (archived)', 'https://github.com/example-org/legacy-importer', (SELECT id FROM workflows WHERE name = 'Default'), true, 'everything', true, 'master', pg_temp.ago(60*24*90)),
(pg_temp.u(205), 'BrandNewProjectWithoutTasksForTheCustomerNotificationDeliveryService', 'https://github.com/example-org/brand-new', (SELECT id FROM workflows WHERE name = 'Default'), false, 'everything', false, 'main', pg_temp.ago(60));

-- A runner whose check of one repository failed: it gets no run of that project for now.
INSERT INTO runner_project_refusals (runner_id, project_id, reason, refused_until, created_at, updated_at) VALUES
(pg_temp.u(401), pg_temp.u(205), 'mise install failed in the repository: mise ERROR tool node@0.0.0 not found', pg_temp.ahead(8), pg_temp.ago(2), pg_temp.ago(2));

-- Two priority groups with one project each. The other projects count as in the last one.
INSERT INTO priority_groups (id, name, position) VALUES
(pg_temp.u(251), 'Customer work', 1),
(pg_temp.u(252), 'Internal tools', 2);
UPDATE projects SET priority_group_id = pg_temp.u(251) WHERE id = pg_temp.u(202);
UPDATE projects SET priority_group_id = pg_temp.u(252) WHERE id = pg_temp.u(203);

INSERT INTO project_runners (project_id, runner_id) VALUES
(pg_temp.u(201), pg_temp.u(401)), (pg_temp.u(201), pg_temp.u(403)),
(pg_temp.u(202), pg_temp.u(401)), (pg_temp.u(202), pg_temp.u(406)),
(pg_temp.u(203), pg_temp.u(401)), (pg_temp.u(203), pg_temp.u(404)),
(pg_temp.u(204), pg_temp.u(402));

UPDATE settings SET
  task_limit_cost_micros = 8000000, task_limit_runs = 25, task_limit_run_seconds = 7200,
  suggestion_project_tool = pg_temp.u(201), suggestion_project_prompt = pg_temp.u(201), suggestion_project_skill = pg_temp.u(201),
  decisions_project_id = pg_temp.u(201);

-- Decision records and concepts ----------------------------------------------------------------------------------
-- What runners reported of two repositories. The records of Demo API bind every project (the setting above).
INSERT INTO repository_indexes (repository_key, repository_url, commit_sha, concept, skipped, indexed_at, created_at, updated_at) VALUES
('example-org__demo-api', 'https://github.com/example-org/demo-api', '0123456789abcdef0123456789abcdef01234567', E'# Demo API\n\nThe API of an example shop. It serves products, carts and orders.\n\n## Left out\n\n- Payments: a provider handles them.\n', '[]', pg_temp.ago(90), pg_temp.ago(60*24*30), pg_temp.ago(90)),
('example-org__shop-frontend', 'git@github.com:example-org/shop-frontend.git', 'fedcba9876543210fedcba9876543210fedcba98', E'# Shop frontend\n\nSells mugs and posters to visitors with and without an account.\n\n## What it does\n\n- Lists and searches products.\n- Keeps a cart across devices.\n\n## What it leaves out\n\n- No marketplace for other sellers.\n- No native app.\n', '[{"path": "decisions/0007-notes-from-the-workshop.md", "reason": "no_front_matter"}]', pg_temp.ago(30), pg_temp.ago(60*24*25), pg_temp.ago(30));

INSERT INTO decision_records (id, repository_key, path, number, title, status, decided_on, superseded_by, retired_to, summary, body, created_at, updated_at) VALUES
(pg_temp.u(1601), 'example-org__demo-api', 'decisions/0001-write-the-api-contract-first.md', 1, 'Write the API contract first', 'accepted', (pg_temp.ago(60*24*60))::date, NULL, NULL, 'Clients and server drifted apart when the handlers were written first.', E'# Write the API contract first\n\n## Context\n\nClients and server drifted apart when the handlers were written first.\n\n## Decision\n\nEvery endpoint starts in the OpenAPI file, and the code is generated from it.\n', pg_temp.ago(60*24*60), pg_temp.ago(30)),
(pg_temp.u(1602), 'example-org__demo-api', 'decisions/0002-sign-every-commit.md', 2, 'Sign every commit', 'accepted', (pg_temp.ago(60*24*45))::date, NULL, NULL, 'The history must show who wrote a change.', E'# Sign every commit\n\n## Context\n\nThe history must show who wrote a change.\n\n## Decision\n\nEvery commit is signed and has a `Signed-off-by` line.\n', pg_temp.ago(60*24*45), pg_temp.ago(30)),
(pg_temp.u(1611), 'example-org__shop-frontend', 'decisions/0001-keep-the-cart-in-the-browser.md', 1, 'Keep the cart in the browser', 'superseded', (pg_temp.ago(60*24*24))::date, '0004', NULL, 'A visitor without an account needs a cart.', E'# Keep the cart in the browser\n\n## Context\n\nA visitor without an account needs a cart.\n\n## Decision\n\nThe cart is stored in the local storage of the browser.\n', pg_temp.ago(60*24*24), pg_temp.ago(30)),
(pg_temp.u(1612), 'example-org__shop-frontend', 'decisions/0002-format-prices-by-hand.md', 2, 'Format prices by hand', 'retired', (pg_temp.ago(60*24*22))::date, NULL, 'docs/style-guide.md', 'Prices showed two decimals in one view and none in another.', E'# Format prices by hand\n\n## Context\n\nPrices showed two decimals in one view and none in another.\n\n## Decision\n\nOne helper formats every price. The rule now stands in the style guide.\n', pg_temp.ago(60*24*22), pg_temp.ago(30)),
(pg_temp.u(1613), 'example-org__shop-frontend', 'decisions/0003-render-product-pages-on-the-server.md', 3, 'Render product pages on the server', 'accepted', (pg_temp.ago(60*24*20))::date, NULL, NULL, 'Search engines must read the name and the price of a product.', E'# Render product pages on the server\n\n## Context\n\nSearch engines must read the name and the price of a product.\n\n## Decision\n\nThe server renders every product page. The cart stays in the browser.\n', pg_temp.ago(60*24*20), pg_temp.ago(30)),
(pg_temp.u(1614), 'example-org__shop-frontend', 'decisions/0004-store-the-cart-on-the-server.md', 4, 'Store the cart on the server', 'accepted', (pg_temp.ago(60*24*10))::date, NULL, NULL, 'People change devices between choosing and paying.', E'# Store the cart on the server\n\n## Context\n\nPeople change devices between choosing and paying.\n\n## Decision\n\nThe server stores the cart and the browser keeps its ID in a cookie.\n', pg_temp.ago(60*24*10), pg_temp.ago(30)),
(pg_temp.u(1615), 'example-org__shop-frontend', 'decisions/0005-offer-a-wish-list.md', 5, 'Offer a wish list', 'proposed', (pg_temp.ago(60*24*2))::date, NULL, NULL, 'Visitors leave the shop to remember a product somewhere else.', E'# Offer a wish list\n\n## Context\n\nVisitors leave the shop to remember a product somewhere else.\n\n## Decision\n\nA signed-in person can save products in one list.\n', pg_temp.ago(60*24*2), pg_temp.ago(30)),
(pg_temp.u(1616), 'example-org__shop-frontend', 'decisions/0006-long-title.md', 6, 'CheckoutPaymentProviderConfigurationForInternationalOrdersWithDeferredCaptureAndPartialRefundsAcrossSeveralCurrencies', 'proposed', (pg_temp.ago(60*24*1))::date, NULL, NULL, 'The title has no space: it must not push the layout wide.', E'# CheckoutPaymentProviderConfigurationForInternationalOrdersWithDeferredCaptureAndPartialRefundsAcrossSeveralCurrencies\n\n## Context\n\nThe title has no space: it must not push the layout wide.\n\n## Decision\n\nNothing is decided yet.\n', pg_temp.ago(60*24*1), pg_temp.ago(30));

-- Tasks ---------------------------------------------------------------------------------------------------------

-- Backlog, new and canceled tasks of people, with the deferred states of a task that was set aside.
INSERT INTO tasks (id, project_id, title, description, priority, state, entry_step_key, created_by, created_by_user_id, deferred_state, deferred_step_status, state_changed_at, created_at, updated_at) VALUES
(pg_temp.u(301), pg_temp.u(201), 'Add rate limiting to the public API', E'Limit the unauthenticated routes to 60 requests a minute per client address.\n\nReturn `429` with a `Retry-After` header.', 'low', 'backlog', 'research', 'user', pg_temp.u(101), NULL, NULL, pg_temp.ago(60*24*9), pg_temp.ago(60*24*9), pg_temp.ago(60*24*9)),
(pg_temp.u(302), pg_temp.u(201), 'Set aside while it ran: migrate the sessions table', 'The migration locks the table for too long. Wait for the maintenance window.', 'normal', 'backlog', 'implement', 'user', pg_temp.u(102), 'active', 'running', pg_temp.ago(60*30), pg_temp.ago(60*24*5), pg_temp.ago(60*30)),
(pg_temp.u(303), pg_temp.u(203), 'Set aside while it needed attention: Größenänderung der Karte', 'Die Karte soll sich beim Ändern der Fenstergröße anpassen: Straßennamen, Öffnungszeiten, Überschriften.', 'normal', 'backlog', 'implement', 'user', pg_temp.u(103), 'needs_attention', NULL, pg_temp.ago(60*50), pg_temp.ago(60*24*6), pg_temp.ago(60*50)),
(pg_temp.u(304), pg_temp.u(201), 'Fix the typo in the README', 'The word "recieve" in the first paragraph.', 'low', 'new', 'research', 'user', pg_temp.u(101), NULL, NULL, pg_temp.ago(40), pg_temp.ago(40), pg_temp.ago(40)),
(pg_temp.u(325), pg_temp.u(201), left(repeat('Rework the export of the invoices, so that it is faster, uses less memory and can be resumed. ', 3), 200), repeat('A description that is long on purpose, so the page shows how it wraps and where it cuts. ', 6), 'high', 'new', 'research', 'user', pg_temp.u(102), NULL, NULL, pg_temp.ago(70), pg_temp.ago(70), pg_temp.ago(70)),
(pg_temp.u(335), pg_temp.u(203), left(repeat('src/modules/geocoding/providers/very/deeply/nested/path/', 6), 200), 'The title has no space: it must not push the layout wide.', 'normal', 'new', 'research', 'user', pg_temp.u(104), NULL, NULL, pg_temp.ago(80), pg_temp.ago(80), pg_temp.ago(80)),
(pg_temp.u(323), pg_temp.u(201), 'Switch the whole API to GraphQL', 'Rejected at the triage: not worth it.', 'normal', 'canceled', 'triage', 'agent', NULL, NULL, NULL, pg_temp.ago(60*24*7), pg_temp.ago(60*24*7 + 90), pg_temp.ago(60*24*7)),
(pg_temp.u(340), pg_temp.u(204), 'Import the old CSV files again', 'The project is archived. The task was canceled before.', 'low', 'canceled', 'research', 'user', pg_temp.u(101), NULL, NULL, pg_temp.ago(60*24*60), pg_temp.ago(60*24*70), pg_temp.ago(60*24*60)),
(pg_temp.u(341), pg_temp.u(202), 'Pick up the new design tokens', 'Use the tokens of the design system.', 'normal', 'new', 'research', 'user', pg_temp.u(102), NULL, NULL, pg_temp.ago(10), pg_temp.ago(10), pg_temp.ago(10));
-- The agent task of the triage: it waits for a person.
INSERT INTO tasks (id, project_id, title, description, priority, state, step_key, step_status, step_entered_at, entry_step_key, runner_id, created_by, suggestion_target, state_changed_at, created_at, updated_at) VALUES
(pg_temp.u(326), pg_temp.u(201), 'Tell the agent which files it may not touch', 'The agent found no rule for generated files. A file with `Code generated` in its first lines should be skipped.', 'normal', 'active', 'triage_approval', 'waiting_for_person', pg_temp.ago(300), 'triage', NULL, 'agent', 'prompt', pg_temp.ago(300), pg_temp.ago(360), pg_temp.ago(300));

-- The default branch of one project is red: its merges are held, and windkraft filed the repair
-- task. A server without a GitHub App forgets this row when it starts.
INSERT INTO tasks (id, project_id, title, description, priority, state, created_by, state_changed_at, created_at, updated_at) VALUES
(pg_temp.u(346), pg_temp.u(203), 'Repair the default branch main: test is red', E'The default branch `main` is red. Windkraft holds the merges of the project until it is green again.\n\nRed checks:\n\n- `test`', 'urgent', 'new', 'system', pg_temp.ago(50), pg_temp.ago(50), pg_temp.ago(50));

INSERT INTO repair_tasks (task_id, branch_key) VALUES (pg_temp.u(346), 'example-org/ueberwachung@main');

INSERT INTO default_branch_checks (project_id, state, head_sha, red_checks, checked_at, held_since, repair_task_id, repair_head_sha) VALUES
(pg_temp.u(203), 'red', '1f0c9d4e7a2b5c8d9e0f1a2b3c4d5e6f7a8b9c0d', '[{"name": "test", "url": "https://github.com/example-org/ueberwachung/actions"}]', pg_temp.ago(1), pg_temp.ago(50), pg_temp.u(346), '1f0c9d4e7a2b5c8d9e0f1a2b3c4d5e6f7a8b9c0d');

-- Tasks in motion: every step status.
INSERT INTO tasks (id, project_id, title, description, priority, state, step_key, step_status, step_entered_at, entry_step_key, runner_id, created_by, created_by_user_id, state_changed_at, created_at, updated_at, ask_level, limit_cost_micros) VALUES
(pg_temp.u(305), pg_temp.u(201), 'Return the number of open tasks in the health route', 'The route `/healthz` may carry a field `open_tasks`.', 'normal', 'active', 'ready', 'waiting', pg_temp.ago(25), 'research', NULL, 'user', pg_temp.u(101), pg_temp.ago(25), pg_temp.ago(60*5), pg_temp.ago(25), 'everything', NULL),
(pg_temp.u(306), pg_temp.u(201), 'Cache the list of projects for one second', 'The list is read on every page. Cache it for a second in the process.', 'high', 'active', 'implement', 'running', pg_temp.ago(20), 'research', pg_temp.u(401), 'user', pg_temp.u(101), pg_temp.ago(20), pg_temp.ago(60*8), pg_temp.ago(20), 'everything', 2000000),
(pg_temp.u(307), pg_temp.u(201), 'Document the error codes', 'Every `problem` code with its status and a sentence.', 'normal', 'active', 'research', 'running', pg_temp.ago(1), 'research', pg_temp.u(401), 'user', pg_temp.u(102), pg_temp.ago(1), pg_temp.ago(60*2), pg_temp.ago(1), 'everything', NULL),
(pg_temp.u(308), pg_temp.u(201), 'Move the sign-in cleanup into its own job', 'It runs inside the request path today.', 'normal', 'active', 'plan_approval', 'waiting_for_person', pg_temp.ago(180), 'research', NULL, 'user', pg_temp.u(101), pg_temp.ago(180), pg_temp.ago(60*24), pg_temp.ago(180), 'everything', NULL),
(pg_temp.u(309), pg_temp.u(201), 'Support more than one GitHub organization', 'Today the allowed logins are one list.', 'high', 'active', 'answers', 'waiting_for_person', pg_temp.ago(95), 'research', NULL, 'user', pg_temp.u(101), pg_temp.ago(95), pg_temp.ago(60*26), pg_temp.ago(95), 'everything', NULL),
(pg_temp.u(310), pg_temp.u(201), 'Show the version of the runner in the list', 'The list shows the name and the account only.', 'normal', 'active', 'ci', 'checking', pg_temp.ago(14), 'research', pg_temp.u(401), 'user', pg_temp.u(103), pg_temp.ago(14), pg_temp.ago(60*30), pg_temp.ago(14), 'everything', NULL),
(pg_temp.u(328), pg_temp.u(202), 'Replace the cart icon', 'The new icon is in the design file.', 'normal', 'active', 'wait_for_merge', 'checking', pg_temp.ago(60*20), 'research', pg_temp.u(401), 'user', pg_temp.u(102), pg_temp.ago(60*20), pg_temp.ago(60*24*3), pg_temp.ago(60*20), 'owner_decisions', NULL),
(pg_temp.u(331), pg_temp.u(203), 'Straßennamen mit Umlauten richtig sortieren', 'Ä, Ö und Ü gehören zu A, O und U. Das ß wie ss. Die Sortierung soll in der Datenbank passieren.', 'normal', 'active', 'review', 'running', pg_temp.ago(7), 'research', pg_temp.u(404), 'user', pg_temp.u(103), pg_temp.ago(7), pg_temp.ago(60*24*2), pg_temp.ago(7), 'everything', NULL);

-- A task that waits for its runner, which is not ready.
INSERT INTO tasks (id, project_id, title, description, priority, state, step_key, step_status, step_entered_at, entry_step_key, runner_id, created_by, created_by_user_id, state_changed_at, created_at, updated_at) VALUES
(pg_temp.u(342), pg_temp.u(202), 'Show the delivery date in the cart', 'The cart names the day the parcel arrives.', 'normal', 'active', 'implement', 'waiting', pg_temp.ago(30), 'research', pg_temp.u(406), 'user', pg_temp.u(102), pg_temp.ago(30), pg_temp.ago(60*2), pg_temp.ago(30));

-- Tasks that need attention: every reason.
INSERT INTO tasks (id, project_id, title, description, priority, state, step_key, entry_step_key, runner_id, created_by, created_by_user_id, attention_reason, attention_detail, attention_at, state_changed_at, created_at, updated_at) VALUES
(pg_temp.u(312), pg_temp.u(201), 'Upgrade the PostgreSQL driver', 'To the newest minor version.', 'normal', 'needs_attention', 'implement', 'research', pg_temp.u(401), 'user', pg_temp.u(101), 'run_failed', 'The agent program ended with exit code 1.', pg_temp.ago(60*4), pg_temp.ago(60*4), pg_temp.ago(60*24*2), pg_temp.ago(60*4)),
(pg_temp.u(313), pg_temp.u(201), 'Make the review stricter', 'The review keeps asking for the same change.', 'normal', 'needs_attention', 'review', 'research', pg_temp.u(401), 'user', pg_temp.u(101), 'visit_limit', 'The step Review ran 5 times. That is the limit of the step.', pg_temp.ago(60*6), pg_temp.ago(60*6), pg_temp.ago(60*24*3), pg_temp.ago(60*6)),
(pg_temp.u(314), pg_temp.u(201), 'A task whose step was deleted', 'The workflow lost the step `lint` after the task entered it.', 'low', 'needs_attention', 'lint', 'research', NULL, 'user', pg_temp.u(102), 'step_missing', 'The workflow has no step with the key lint.', pg_temp.ago(60*24), pg_temp.ago(60*24), pg_temp.ago(60*24*4), pg_temp.ago(60*24)),
(pg_temp.u(315), pg_temp.u(202), 'Stopped by a person', 'The run was stopped from the terminal.', 'normal', 'needs_attention', 'implement', 'research', pg_temp.u(401), 'user', pg_temp.u(102), 'stopped', 'A person stopped the run.', pg_temp.ago(60*8), pg_temp.ago(60*8), pg_temp.ago(60*24*2), pg_temp.ago(60*8)),
(pg_temp.u(316), pg_temp.u(201), 'The runner went away during the run', 'The host was restarted.', 'normal', 'needs_attention', 'implement', 'research', pg_temp.u(402), 'user', pg_temp.u(101), 'runner_lost', 'The runner runner-offline did not answer for 10 minutes.', pg_temp.ago(60*24*3), pg_temp.ago(60*24*3), pg_temp.ago(60*24*4), pg_temp.ago(60*24*3)),
(pg_temp.u(317), pg_temp.u(201), 'The CI never answered', 'The check waited for a status that the repository does not report.', 'normal', 'needs_attention', 'ci', 'research', pg_temp.u(401), 'user', pg_temp.u(103), 'check_timeout', 'The check Wait for CI timed out after 3600 seconds.', pg_temp.ago(60*10), pg_temp.ago(60*10), pg_temp.ago(60*24*2), pg_temp.ago(60*10)),
(pg_temp.u(318), pg_temp.u(201), 'The pull request cannot be read', 'GitHub answered with an error.', 'high', 'needs_attention', 'ci', 'research', pg_temp.u(401), 'user', pg_temp.u(103), 'check_error', 'GitHub answered 502 for the pull request.', pg_temp.ago(60*11), pg_temp.ago(60*11), pg_temp.ago(60*24*2), pg_temp.ago(60*11)),
(pg_temp.u(319), pg_temp.u(203), 'Der Agent kommt nicht weiter', 'Der Agent hat keine Zugriffsrechte auf das Repository der Kartendaten.', 'normal', 'needs_attention', 'implement', 'research', pg_temp.u(401), 'user', pg_temp.u(103), 'agent_blocked', 'Ich kann das Repository der Kartendaten nicht lesen. Bitte Zugriff für den Account freigeben (Zeile 12 der Datei „Zugriff.md“).', pg_temp.ago(60*3), pg_temp.ago(60*3), pg_temp.ago(60*24), pg_temp.ago(60*3)),
(pg_temp.u(320), pg_temp.u(201), 'The limit of the account was reached', 'The agent hit the limit of the plan.', 'normal', 'needs_attention', 'implement', 'research', pg_temp.u(401), 'user', pg_temp.u(101), 'limit_reached', 'The account google-lab has no quota left until tomorrow.', pg_temp.ago(60*2), pg_temp.ago(60*2), pg_temp.ago(60*24), pg_temp.ago(60*2)),
(pg_temp.u(336), pg_temp.u(201), 'A run that took too long', 'The tests of the project need more than the time of a run.', 'normal', 'needs_attention', 'implement', 'research', pg_temp.u(401), 'user', pg_temp.u(101), 'run_failed', 'The run took longer than 7200 seconds.', pg_temp.ago(60*12), pg_temp.ago(60*12), pg_temp.ago(60*24*2), pg_temp.ago(60*12)),
(pg_temp.u(337), pg_temp.u(203), 'A run without a result', 'The agent ended without writing its result.', 'normal', 'needs_attention', 'research', 'research', pg_temp.u(404), 'user', pg_temp.u(103), 'run_failed', 'The agent ended without a result file.', pg_temp.ago(60*13), pg_temp.ago(60*13), pg_temp.ago(60*24*2), pg_temp.ago(60*13)),
(pg_temp.u(338), pg_temp.u(202), 'A result that is not valid', 'The result named an outcome that the step does not know.', 'normal', 'needs_attention', 'plan', 'research', pg_temp.u(401), 'user', pg_temp.u(102), 'run_failed', 'The result is not valid: the outcome "maybe" is not an outcome of the step Plan.', pg_temp.ago(60*14), pg_temp.ago(60*14), pg_temp.ago(60*24*2), pg_temp.ago(60*14)),
(pg_temp.u(339), pg_temp.u(201), 'The runner broke', 'The work directory could not be created.', 'normal', 'needs_attention', 'implement', 'research', pg_temp.u(403), 'user', pg_temp.u(101), 'run_failed', 'The runner could not create the work directory: no space left on device.', pg_temp.ago(60*15), pg_temp.ago(60*15), pg_temp.ago(60*24*2), pg_temp.ago(60*15));

-- A waiting item that is held on purpose, until another task of the demo is done.
INSERT INTO task_holds (task_id, reason, until_task_id, user_id, created_at) VALUES
(pg_temp.u(308), 'The plan builds on the list of logins of the other task.', pg_temp.u(309), pg_temp.u(101), pg_temp.ago(120));

-- Done tasks.
INSERT INTO tasks (id, project_id, title, description, priority, state, step_key, entry_step_key, pull_request_url, runner_id, created_by, created_by_user_id, parent_task_id, suggestion_target, state_changed_at, created_at, updated_at, done_acknowledged_at) VALUES
(pg_temp.u(321), pg_temp.u(201), 'Add the field `closed_at` to the task list', E'The list shows the state only. A person wants to see **when** it was closed.\n\n- Add the field to the API.\n- Show it in the table.\n- Write the migration so that it does not lock the table.', 'normal', 'done', NULL, 'research', 'https://github.com/example-org/demo-api/pull/412', pg_temp.u(401), 'user', pg_temp.u(101), NULL, NULL, pg_temp.ago(60*24*5), pg_temp.ago(60*24*9), pg_temp.ago(60*24*5), NULL),
(pg_temp.u(322), pg_temp.u(203), 'Öffnungszeiten der Büros anzeigen', 'Die Karte zeigt die Öffnungszeiten der Büros: „Mo–Fr 8–17 Uhr“, am Samstag geschlossen. Größere Schrift für die Überschrift.', 'high', 'done', NULL, 'research', 'https://github.com/example-org/ueberwachung/pull/18', pg_temp.u(401), 'user', pg_temp.u(103), NULL, NULL, pg_temp.ago(60*24*2), pg_temp.ago(60*24*5), pg_temp.ago(60*24*2), pg_temp.ago(60*24)),
(pg_temp.u(324), pg_temp.u(201), 'The skill for the review should name the generated files', 'Seen while a review ran: it read a generated file line by line.', 'low', 'done', NULL, 'triage', 'https://github.com/example-org/demo-api/pull/415', pg_temp.u(401), 'agent', NULL, pg_temp.u(321), 'skill', pg_temp.ago(60*24*3), pg_temp.ago(60*24*5), pg_temp.ago(60*24*3), NULL),
(pg_temp.u(327), pg_temp.u(201), 'Mail template of the weekly summary', 'The template of the first mail of the weekly summary.', 'normal', 'done', NULL, 'research', 'https://github.com/example-org/demo-api/pull/419', pg_temp.u(401), 'user', pg_temp.u(103), NULL, NULL, pg_temp.ago(60*24*2), pg_temp.ago(60*24*4), pg_temp.ago(60*24*2), NULL),
(pg_temp.u(329), pg_temp.u(202), 'Update the footer links', 'The legal links changed.', 'low', 'done', NULL, 'research', 'https://github.com/example-org/shop-frontend/pull/77', pg_temp.u(401), 'user', pg_temp.u(102), NULL, NULL, pg_temp.ago(60*24*6), pg_temp.ago(60*24*8), pg_temp.ago(60*24*6), pg_temp.ago(60*24*5)),
(pg_temp.u(330), pg_temp.u(204), 'Last fix before the archive', 'The importer stops here.', 'low', 'done', NULL, 'research', NULL, pg_temp.u(402), 'user', pg_temp.u(101), NULL, NULL, pg_temp.ago(60*24*75), pg_temp.ago(60*24*80), pg_temp.ago(60*24*75), pg_temp.ago(60*24*74)),
(pg_temp.u(332), pg_temp.u(201), 'A description with more than 300 characters', repeat('This sentence makes the description longer than three hundred characters, on purpose. ', 5), 'normal', 'done', NULL, 'research', 'https://github.com/example-org/demo-api/pull/420', pg_temp.u(401), 'user', pg_temp.u(104), NULL, NULL, pg_temp.ago(60*24*4), pg_temp.ago(60*24*6), pg_temp.ago(60*24*4), pg_temp.ago(60*24*3));

-- A concept task: it named the workflow Concept and waits for the approval that only a person gives.
INSERT INTO tasks (id, project_id, title, description, priority, state, step_key, step_status, step_entered_at, created_by, created_by_user_id, state_changed_at, created_at, updated_at, workflow_id, attention_audience) VALUES
(pg_temp.u(343), pg_temp.u(201), 'Concept: keys for partners of the public API', E'## Goal\n\nA partner calls the public API with a key of its own. Today every caller is anonymous.\n\n## Acceptance criteria\n\n- A person creates and revokes a key in the app.\n- A request with a key has a rate limit of its own.\n\n## Out of scope\n\nBilling partners by the request.\n\n## Cost\n\nAbout 4 runs, around 3 USD. An estimate from tasks of the same size. No running cost.\n\n## Projects\n\n- Demo API: the keys and the rate limit.\n- Shop frontend: no change.\n\n## Assumptions\n\n- A key does not expire, because nobody asked for it.', 'normal', 'active', 'concept_approval', 'waiting_for_person', pg_temp.ago(50), 'user', pg_temp.u(101), pg_temp.ago(50), pg_temp.ago(60*3), pg_temp.ago(50), (SELECT id FROM workflows WHERE builtin = 'concept'), 'person');

-- One task is held on Ready by a running one, and one carries a link an agent
-- proposed.
INSERT INTO task_dependencies (task_id, blocked_by_id, created_by, created_at) VALUES
(pg_temp.u(305), pg_temp.u(306), 'user', pg_temp.ago(25)),
(pg_temp.u(308), pg_temp.u(307), 'agent', pg_temp.ago(180));

-- One task was found again by the run of another one.
INSERT INTO task_reports (task_id, reporter_id, duplicate, created_at) VALUES
(pg_temp.u(301), pg_temp.u(327), false, pg_temp.ago(60*24*2));

-- Releases of demo-api: 0.8.0 is published with one unfinished task, 0.9.0 is planned, some tasks
-- are on next, and one task shipped earlier than planned.
INSERT INTO project_releases (project_id, version, published_at) VALUES
(pg_temp.u(201), '0.8.0', pg_temp.ago(60*60));
UPDATE tasks SET target_release = '0.8.0', released_in = '0.8.0' WHERE id IN (pg_temp.u(321), pg_temp.u(332));
UPDATE tasks SET target_release = '0.9.0', released_in = '0.8.0' WHERE id = pg_temp.u(324);
UPDATE tasks SET target_release = '0.8.0' WHERE id = pg_temp.u(312);
UPDATE tasks SET target_release = '0.9.0' WHERE id IN (pg_temp.u(301), pg_temp.u(306), pg_temp.u(308), pg_temp.u(310), pg_temp.u(327));
UPDATE tasks SET target_release = 'next' WHERE id IN (pg_temp.u(304), pg_temp.u(307));
-- Both were planned for 0.9.0 first. Only the move of the orchestrator has a reason.
INSERT INTO task_release_moves (task_id, from_release, to_release, user_id, by_orchestrator, reason, created_at) VALUES
(pg_temp.u(304), '0.9.0', 'next', pg_temp.u(101), false, NULL, pg_temp.ago(60*30)),
(pg_temp.u(307), '0.9.0', 'next', NULL, true, 'The research is not finished, and it held the release back.', pg_temp.ago(60*20));

-- 0.8.0 was compared with the tags: one task is first in the next tag and one was not checked.
UPDATE project_releases SET tag_check_state = 'done', tag_check_requested_at = pg_temp.ago(60*59), tag_checked_at = pg_temp.ago(60*59)
WHERE project_id = pg_temp.u(201) AND version = '0.8.0';
INSERT INTO task_tag_checks (task_id, merge_commit_sha, tag_version, reason, checked_at) VALUES
(pg_temp.u(321), '1111111111111111111111111111111111111111', '0.8.0', '', pg_temp.ago(60*59)),
(pg_temp.u(324), '2222222222222222222222222222222222222222', '0.8.1', '', pg_temp.ago(60*59)),
(pg_temp.u(332), NULL, NULL, 'no_pull_request', pg_temp.ago(60*59));

-- The orchestrator is off, so every waiting task needs a person. One was passed on before it was switched off.
UPDATE tasks SET passed_on_reason = 'The agent cannot read the repository of the map data. Only a person can grant the access.', person_reason = 'passed_on' WHERE id = pg_temp.u(319);
UPDATE users SET notify_orchestrator = true WHERE id = pg_temp.u(102);
-- How urgent each waiting item is: the app shows it while the orchestrator is on.
UPDATE tasks SET attention_level = 'important' WHERE state = 'needs_attention' OR step_status = 'waiting_for_person';
UPDATE tasks SET attention_level = 'urgent' WHERE id = pg_temp.u(316);
UPDATE tasks SET attention_level = 'normal' WHERE id = pg_temp.u(314);

-- The questions that an agent kept at the step Answers.
UPDATE tasks SET kept_questions = '[
 {"id":"q1","title":"Which organizations?","body":"One list of logins today. Should each organization have its own list?","kind":"single","options":[{"label":"One list"},{"label":"One list for each organization"}],"recommended_options":["One list for each organization"],"recommended":"The lists differ in what a person may do."},
 {"id":"q2","title":"Free text","body":"Anything the agent should know?","kind":"text","recommended":"No."}]'::jsonb
WHERE id = pg_temp.u(309);

INSERT INTO task_step_counters (task_id, step_key, visits, failures) VALUES
(pg_temp.u(313), 'implement', 5, 0), (pg_temp.u(313), 'review', 5, 0),
(pg_temp.u(312), 'implement', 2, 1),
(pg_temp.u(321), 'research', 1, 0), (pg_temp.u(321), 'plan', 1, 0), (pg_temp.u(321), 'implement', 2, 0), (pg_temp.u(321), 'review', 1, 0), (pg_temp.u(321), 'ci', 2, 1),
(pg_temp.u(306), 'implement', 1, 0),
(pg_temp.u(310), 'implement', 1, 0),
(pg_temp.u(343), 'research', 1, 0), (pg_temp.u(343), 'concept', 1, 0);

-- Sources of incoming issues and their items ------------------------------------------------------

-- A source and its items are only its owner's to see. A person who signed in
-- before the load owns them, so their pages are not empty. Else demo_anna does.
CREATE FUNCTION pg_temp.source_owner() RETURNS uuid LANGUAGE sql STABLE AS
$$ SELECT COALESCE((SELECT id FROM users WHERE github_id > 0 ORDER BY created_at, id LIMIT 1), pg_temp.u(101)) $$;

INSERT INTO sources (id, owner_user_id, kind, name, external_key, project_id, start_labels, start_authors, enabled, reconciled_at, created_at, updated_at) VALUES
(pg_temp.u(1101), pg_temp.source_owner(), 'github', 'Demo API issues', 'example-org/demo-api', pg_temp.u(201), '{agent}', '{demo_anna}', true, pg_temp.ago(5), pg_temp.ago(60*24*20), pg_temp.ago(5)),
(pg_temp.u(1102), pg_temp.source_owner(), 'linear', 'Shop team, switched off', 'demo-team-shop', pg_temp.u(202), '{}', '{}', false, NULL, pg_temp.ago(60*24*15), pg_temp.ago(60*24*3));

INSERT INTO incoming_items (id, owner_user_id, source_id, kind, external_id, number_label, url, title, body, author, labels, state, task_id, decided_by_user_id, created_at, updated_at) VALUES
(pg_temp.u(1111), pg_temp.source_owner(), pg_temp.u(1101), 'github', 'demo-issue-1', '#41', 'https://github.com/example-org/demo-api/issues/41', 'The export times out for large accounts', 'The download stops after 30 seconds.', 'demo_guest', '{bug}', 'waiting', NULL, NULL, pg_temp.ago(90), pg_temp.ago(90)),
(pg_temp.u(1112), pg_temp.source_owner(), pg_temp.u(1101), 'github', 'demo-issue-2', '#38', 'https://github.com/example-org/demo-api/issues/38', 'Fix the typo in the README', 'The word "recieve" in the first paragraph.', 'demo_ben', '{}', 'started', pg_temp.u(304), pg_temp.u(101), pg_temp.ago(45), pg_temp.ago(40)),
(pg_temp.u(1113), pg_temp.source_owner(), pg_temp.u(1101), 'github', 'demo-issue-3', '#35', 'https://github.com/example-org/demo-api/issues/35', 'Question about the license', 'Which license applies to the client?', 'demo_guest', '{question}', 'ignored', NULL, pg_temp.u(102), pg_temp.ago(60*24*2), pg_temp.ago(60*24));

-- Sessions and runs ------------------------------------------------------------------------------------------------

INSERT INTO sessions (id, task_id, step_key, step_name, runner_id, account, agent_type, model, ended, agent_session_id, created_at) VALUES
(pg_temp.u(536), pg_temp.u(343), 'concept', 'Concept', pg_temp.u(401), 'team-anthropic', 'claude', 'opus', true, 'demo-agent-session-536', pg_temp.ago(62)),
(pg_temp.u(537), pg_temp.u(310), 'implement', 'Implement', pg_temp.u(401), 'team-anthropic', 'claude', 'sonnet', true, 'demo-agent-session-537', pg_temp.ago(48)),
(pg_temp.u(501), pg_temp.u(306), 'implement', 'Implement', pg_temp.u(401), 'team-anthropic', 'claude', 'sonnet', false, 'demo-agent-session-501', pg_temp.ago(20)),
(pg_temp.u(502), pg_temp.u(307), 'research', 'Research', pg_temp.u(401), 'team-anthropic', 'claude', 'sonnet', false, NULL, pg_temp.ago(1)),
(pg_temp.u(503), pg_temp.u(321), 'research', 'Research', pg_temp.u(401), 'team-anthropic', 'claude', 'sonnet', true, 'demo-agent-session-503', pg_temp.ago(60*24*9)),
(pg_temp.u(504), pg_temp.u(321), 'plan', 'Plan', pg_temp.u(401), 'team-anthropic', 'claude', 'opus', true, 'demo-agent-session-504', pg_temp.ago(60*24*8)),
(pg_temp.u(505), pg_temp.u(321), 'implement', 'Implement', pg_temp.u(401), 'team-anthropic', 'claude', 'sonnet', true, 'demo-agent-session-505', pg_temp.ago(60*24*7)),
(pg_temp.u(506), pg_temp.u(321), 'review', 'Review', pg_temp.u(401), 'team-openai', 'codex', 'gpt-5', true, 'demo-agent-session-506', pg_temp.ago(60*24*6)),
(pg_temp.u(507), pg_temp.u(312), 'implement', 'Implement', pg_temp.u(401), 'team-anthropic', 'claude', 'sonnet', false, 'demo-agent-session-507', pg_temp.ago(60*5)),
(pg_temp.u(508), pg_temp.u(313), 'review', 'Review', pg_temp.u(401), 'team-anthropic', 'claude', 'opus', false, 'demo-agent-session-508', pg_temp.ago(60*24)),
(pg_temp.u(510), pg_temp.u(315), 'implement', 'Implement', pg_temp.u(401), 'team-anthropic', 'claude', 'sonnet', false, NULL, pg_temp.ago(60*9)),
(pg_temp.u(511), pg_temp.u(316), 'implement', 'Implement', pg_temp.u(402), 'team-openai', 'codex', 'gpt-5', false, NULL, pg_temp.ago(60*24*3 + 20)),
(pg_temp.u(512), pg_temp.u(319), 'implement', 'Implement', pg_temp.u(401), 'team-anthropic', 'claude', 'sonnet', false, 'demo-agent-session-512', pg_temp.ago(60*4)),
(pg_temp.u(513), pg_temp.u(320), 'implement', 'Implement', pg_temp.u(404), 'google-lab', 'antigravity', 'gemini-pro', false, NULL, pg_temp.ago(60*3)),
(pg_temp.u(514), pg_temp.u(322), 'implement', 'Implement', pg_temp.u(401), 'team-anthropic', 'claude', 'sonnet', true, 'demo-agent-session-514', pg_temp.ago(60*24*4)),
(pg_temp.u(515), pg_temp.u(331), 'review', 'Review', pg_temp.u(404), 'team-anthropic', 'claude', 'opus', false, 'demo-agent-session-515', pg_temp.ago(7)),
(pg_temp.u(516), pg_temp.u(336), 'implement', 'Implement', pg_temp.u(401), 'team-anthropic', 'claude', 'sonnet', false, NULL, pg_temp.ago(60*16)),
(pg_temp.u(517), pg_temp.u(337), 'research', 'Research', pg_temp.u(404), 'local-models', 'opencode', 'local/qwen', false, NULL, pg_temp.ago(60*14)),
(pg_temp.u(518), pg_temp.u(338), 'plan', 'Plan', pg_temp.u(401), 'team-anthropic', 'claude', 'opus', false, NULL, pg_temp.ago(60*15)),
(pg_temp.u(519), pg_temp.u(339), 'implement', 'Implement', pg_temp.u(403), 'team-anthropic', 'claude', 'sonnet', false, NULL, pg_temp.ago(60*16));

INSERT INTO runs (id, session_id, attempt, state, outcome, failure, failure_detail, exit_code, started_at, ended_at, created_at, finished_received_at,
  usage_requests, usage_costed_requests, usage_input_tokens, usage_output_tokens, usage_cache_read_tokens, usage_cache_creation_tokens, usage_cost_micros, usage_models, account, family, skills_repository_url, skills_commit) VALUES
-- the concept that waits for its approval
(pg_temp.u(636), pg_temp.u(536), 1, 'succeeded', 'written', NULL, NULL, 0, pg_temp.ago(62), pg_temp.ago(50), pg_temp.ago(62), pg_temp.ago(50), 18, 18, 72000, 12000, 530000, 41000, 1900000, '{claude-opus-5-5}', 'team-anthropic', 'anthropic', NULL, NULL),
-- the change that waits for CI
(pg_temp.u(637), pg_temp.u(537), 1, 'succeeded', 'implemented', NULL, NULL, 0, pg_temp.ago(47), pg_temp.ago(18), pg_temp.ago(48), pg_temp.ago(18), 24, 24, 96000, 18000, 900000, 60000, 1200000, '{claude-sonnet-5-5}', 'team-anthropic', 'anthropic', NULL, NULL),
-- running and starting
(pg_temp.u(601), pg_temp.u(501), 1, 'running', NULL, NULL, NULL, NULL, pg_temp.ago(19), NULL, pg_temp.ago(20), NULL, 14, 14, 52000, 9100, 410000, 31000, 640000, '{claude-sonnet-5-5}', 'team-anthropic', 'anthropic', NULL, NULL),
(pg_temp.u(602), pg_temp.u(502), 1, 'starting', NULL, NULL, NULL, NULL, NULL, NULL, pg_temp.ago(1), NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, 'team-anthropic', 'anthropic', NULL, NULL),
(pg_temp.u(615), pg_temp.u(515), 1, 'running', NULL, NULL, NULL, NULL, pg_temp.ago(6), NULL, pg_temp.ago(7), NULL, 3, 3, 11000, 1900, 52000, 8000, 130000, '{claude-opus-5-5}', 'team-anthropic', 'anthropic', NULL, NULL),
-- succeeded: the task that is done
(pg_temp.u(603), pg_temp.u(503), 1, 'succeeded', 'no_questions', NULL, NULL, 0, pg_temp.ago(60*24*9), pg_temp.ago(60*24*9 - 12), pg_temp.ago(60*24*9), pg_temp.ago(60*24*9 - 12), 21, 21, 88000, 14000, 700000, 52000, 910000, '{claude-sonnet-5-5}', 'team-anthropic', 'anthropic', 'https://github.com/example-org/skills', '0123456789abcdef0123456789abcdef01234567'),
(pg_temp.u(604), pg_temp.u(504), 1, 'succeeded', 'planned', NULL, NULL, 0, pg_temp.ago(60*24*8), pg_temp.ago(60*24*8 - 25), pg_temp.ago(60*24*8), pg_temp.ago(60*24*8 - 25), 33, 33, 120000, 31000, 1100000, 80000, 4300000, '{claude-opus-5-5}', 'team-anthropic', 'anthropic', NULL, NULL),
(pg_temp.u(605), pg_temp.u(505), 1, 'succeeded', 'implemented', NULL, NULL, 0, pg_temp.ago(60*24*7), pg_temp.ago(60*24*7 - 55), pg_temp.ago(60*24*7), pg_temp.ago(60*24*7 - 55), 61, 61, 210000, 52000, 3900000, 140000, 2700000, '{claude-sonnet-5-5}', 'team-anthropic', 'anthropic', NULL, NULL),
(pg_temp.u(606), pg_temp.u(506), 1, 'succeeded', 'changes_requested', NULL, NULL, 0, pg_temp.ago(60*24*6), pg_temp.ago(60*24*6 - 9), pg_temp.ago(60*24*6), pg_temp.ago(60*24*6 - 9), 12, 12, 64000, 7000, 0, 0, 380000, '{gpt-5}', 'team-openai', 'openai', NULL, NULL),
(pg_temp.u(607), pg_temp.u(506), 2, 'succeeded', 'approved', NULL, NULL, 0, pg_temp.ago(60*24*5 + 300), pg_temp.ago(60*24*5 + 291), pg_temp.ago(60*24*5 + 300), pg_temp.ago(60*24*5 + 291), 9, 9, 52000, 4000, 0, 0, 290000, '{gpt-5}', 'team-openai', 'openai', NULL, NULL),
(pg_temp.u(608), pg_temp.u(514), 1, 'succeeded', 'implemented', NULL, NULL, 0, pg_temp.ago(60*24*4), pg_temp.ago(60*24*4 - 31), pg_temp.ago(60*24*4), pg_temp.ago(60*24*4 - 31), 40, 40, 150000, 38000, 2400000, 90000, 1900000, '{claude-sonnet-5-5}', 'team-anthropic', 'anthropic', NULL, NULL),
-- the review that asked again and again
(pg_temp.u(609), pg_temp.u(508), 1, 'succeeded', 'changes_requested', NULL, NULL, 0, pg_temp.ago(60*24), pg_temp.ago(60*24 - 7), pg_temp.ago(60*24), pg_temp.ago(60*24 - 7), 8, 8, 30000, 5000, 0, 90000, 450000, '{claude-opus-5-5}', 'team-anthropic', 'anthropic', NULL, NULL),
(pg_temp.u(610), pg_temp.u(508), 2, 'succeeded', 'changes_requested', NULL, NULL, 0, pg_temp.ago(60*20), pg_temp.ago(60*20 - 8), pg_temp.ago(60*20), pg_temp.ago(60*20 - 8), 8, 8, 31000, 5200, 0, 0, 470000, '{claude-opus-5-5}', 'team-anthropic', 'anthropic', NULL, NULL),
-- every kind of failure
(pg_temp.u(611), pg_temp.u(507), 1, 'failed', NULL, 'exit_code', 'The agent program ended with exit code 1. The last line: error: could not resolve the module github.com/jackc/pgx/v6', 1, pg_temp.ago(60*5), pg_temp.ago(60*5 - 4), pg_temp.ago(60*5), pg_temp.ago(60*5 - 4), 5, 5, 20000, 1500, 0, 0, 90000, '{claude-sonnet-5-5}', 'team-anthropic', 'anthropic', NULL, NULL),
(pg_temp.u(612), pg_temp.u(516), 1, 'failed', NULL, 'timeout', 'The run took longer than 7200 seconds and was stopped.', NULL, pg_temp.ago(60*16 + 120), pg_temp.ago(60*12), pg_temp.ago(60*16 + 120), pg_temp.ago(60*12), 180, 180, 900000, 210000, 9000000, 400000, 8100000, '{claude-sonnet-5-5}', 'team-anthropic', 'anthropic', NULL, NULL),
(pg_temp.u(613), pg_temp.u(517), 1, 'failed', NULL, 'no_result', 'The agent ended without a result file.', 0, pg_temp.ago(60*14), pg_temp.ago(60*13), pg_temp.ago(60*14), pg_temp.ago(60*13), 2, NULL, 3000, 200, 0, 0, NULL, '{local/qwen}', 'local-models', 'other', NULL, NULL),
(pg_temp.u(614), pg_temp.u(518), 1, 'failed', NULL, 'invalid_result', 'The result is not valid: the outcome "maybe" is not an outcome of the step Plan.', 0, pg_temp.ago(60*15), pg_temp.ago(60*14), pg_temp.ago(60*15), pg_temp.ago(60*14), 4, 4, 18000, 2600, 0, 0, 330000, '{claude-opus-5-5}', 'team-anthropic', 'anthropic', NULL, NULL),
(pg_temp.u(616), pg_temp.u(513), 1, 'failed', NULL, 'usage_limit', 'The account google-lab has no quota left. The next window starts in 5 hours.', 1, pg_temp.ago(60*3), pg_temp.ago(60*3 - 1), pg_temp.ago(60*3), pg_temp.ago(60*3 - 1), 1, NULL, 900, 0, 0, 0, NULL, '{gemini-pro}', 'google-lab', 'google', NULL, NULL),
(pg_temp.u(617), pg_temp.u(519), 1, 'failed', NULL, 'runner_error', 'The runner could not create the work directory: no space left on device.', NULL, NULL, pg_temp.ago(60*15), pg_temp.ago(60*16), pg_temp.ago(60*15), NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, 'team-anthropic', 'anthropic', NULL, NULL),
-- stopped, lost and blocked
(pg_temp.u(618), pg_temp.u(510), 1, 'stopped', NULL, NULL, NULL, NULL, pg_temp.ago(60*9), pg_temp.ago(60*8), pg_temp.ago(60*9), NULL, 17, 17, 66000, 12000, 500000, 30000, 760000, '{claude-sonnet-5-5}', 'team-anthropic', 'anthropic', NULL, NULL),
(pg_temp.u(619), pg_temp.u(511), 1, 'lost', NULL, NULL, NULL, NULL, pg_temp.ago(60*24*3 + 20), pg_temp.ago(60*24*3), pg_temp.ago(60*24*3 + 20), NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, 'team-openai', 'openai', NULL, NULL),
(pg_temp.u(620), pg_temp.u(512), 1, 'succeeded', 'blocked', NULL, NULL, 0, pg_temp.ago(60*4), pg_temp.ago(60*3 + 50), pg_temp.ago(60*4), pg_temp.ago(60*3 + 50), 6, 6, 21000, 2800, 90000, 9000, 150000, '{claude-sonnet-5-5}', 'team-anthropic', 'anthropic', NULL, NULL);

-- What the runs of the task that is done started with: values, none, and a program that reports
-- neither plugins nor skills.
UPDATE runs SET brief_bytes = v.brief, plugins = v.plugins::jsonb, skills = v.skills::text[] FROM (VALUES
  (pg_temp.u(603), 38400, '[{"id":"conventions@example-org","version":"1.4.0"}]', '{conventions:writing}'),
  (pg_temp.u(604), 45100, '[]', '{}'),
  (pg_temp.u(605), 49152, '[{"id":"conventions@example-org","version":"1.4.0"},{"id":"release-notes@example-org","version":""}]',
    '{commit,conventions:go,conventions:writing}'),
  (pg_temp.u(606), 31700, NULL, NULL),
  (pg_temp.u(608), 41200, '[{"id":"conventions@example-org","version":"1.4.0"}]', '{conventions:go}')
) AS v (run_id, brief, plugins, skills) WHERE runs.id = v.run_id;

UPDATE tasks SET current_run_id = pg_temp.u(601) WHERE id = pg_temp.u(306);
UPDATE tasks SET current_run_id = pg_temp.u(602) WHERE id = pg_temp.u(307);
UPDATE tasks SET current_run_id = pg_temp.u(615) WHERE id = pg_temp.u(331);
UPDATE tasks SET current_run_id = pg_temp.u(611) WHERE id = pg_temp.u(312);
UPDATE tasks SET current_run_id = pg_temp.u(610) WHERE id = pg_temp.u(313);
UPDATE tasks SET current_run_id = pg_temp.u(618) WHERE id = pg_temp.u(315);
UPDATE tasks SET current_run_id = pg_temp.u(619) WHERE id = pg_temp.u(316);
UPDATE tasks SET current_run_id = pg_temp.u(620) WHERE id = pg_temp.u(319);
UPDATE tasks SET current_run_id = pg_temp.u(616) WHERE id = pg_temp.u(320);
UPDATE tasks SET current_run_id = pg_temp.u(612) WHERE id = pg_temp.u(336);
UPDATE tasks SET current_run_id = pg_temp.u(613) WHERE id = pg_temp.u(337);
UPDATE tasks SET current_run_id = pg_temp.u(614) WHERE id = pg_temp.u(338);
UPDATE tasks SET current_run_id = pg_temp.u(617) WHERE id = pg_temp.u(339);

-- The single requests of the runs that ended well, spread over the minutes of each run.
INSERT INTO usage_events (run_id, request_id, model, input_tokens, output_tokens, cache_read_tokens, cache_creation_tokens, cost_micros, duration_ms, query_source, speed, occurred_at)
SELECT r.id, 'req_' || right(r.id::text, 4) || '_' || s.n,
       CASE WHEN r.usage_models[1] LIKE 'claude-opus%' THEN 'claude-opus-5-5' WHEN r.usage_models[1] LIKE 'claude-sonnet%' THEN 'claude-sonnet-5-5' ELSE r.usage_models[1] END,
       4000 + s.n * 700, 300 + s.n * 90, s.n * 20000, CASE WHEN s.n % 5 = 0 THEN 6000 ELSE 0 END,
       CASE WHEN s.n % 6 = 5 THEN NULL ELSE 30000 + s.n * 9000 END, 2000 + s.n * 350,
       CASE WHEN s.n % 4 = 0 THEN 'subagent' ELSE 'main' END, CASE WHEN s.n % 9 = 0 THEN 'fast' ELSE '' END,
       r.started_at + make_interval(secs => s.n * 40)
FROM runs r CROSS JOIN generate_series(1, 6) AS s(n)
WHERE r.state = 'succeeded' AND r.usage_models IS NOT NULL AND r.started_at IS NOT NULL;
INSERT INTO usage_events (run_id, request_id, model, input_tokens, output_tokens, cache_read_tokens, cache_creation_tokens, cost_micros, duration_ms, query_source, speed, occurred_at)
SELECT pg_temp.u(601), 'req_live_' || s.n, 'claude-sonnet-5-5', 5000 + s.n * 200, 400 + s.n * 30, s.n * 15000, 0, 40000 + s.n * 1000, 2500, 'main', '', pg_temp.ago(19 - s.n)
FROM generate_series(1, 5) AS s(n);
-- Codex reports no cost, so windkraft estimated the cost of its runs.
UPDATE runs SET usage_estimated_requests = usage_costed_requests WHERE id IN (pg_temp.u(606), pg_temp.u(607));
UPDATE usage_events SET cost_estimated = true WHERE run_id IN (pg_temp.u(606), pg_temp.u(607)) AND cost_micros IS NOT NULL;

-- Human requests and their questions --------------------------------------------------------------------------------

INSERT INTO human_requests (id, task_id, step_key, kind, instruction, outcomes, closed_at, resolution, outcome, answered_by_user_id, created_at) VALUES
(pg_temp.u(801), pg_temp.u(308), 'plan_approval', 'approval', 'Read the plan in the description. Approve it to let the agent implement it, or reject it with a comment to get a new plan.', '{approve,reject}', NULL, NULL, NULL, NULL, pg_temp.ago(180)),
(pg_temp.u(802), pg_temp.u(309), 'answers', 'answers', 'Answer the questions of the agent. The recommended answer is filled in or selected: change it where you disagree.', '{answered}', NULL, NULL, NULL, NULL, pg_temp.ago(95)),
(pg_temp.u(803), pg_temp.u(326), 'triage_approval', 'approval', 'Read the judgment of the agent. Approve the task to let it run, or reject it with a reason to cancel it.', '{approve,reject}', NULL, NULL, NULL, NULL, pg_temp.ago(300)),
(pg_temp.u(804), pg_temp.u(321), 'plan_approval', 'approval', 'Read the plan in the description. Approve it to let the agent implement it, or reject it with a comment to get a new plan.', '{approve,reject}', pg_temp.ago(60*24*7 + 40), 'answered', 'approve', pg_temp.u(101), pg_temp.ago(60*24*8 - 30)),
(pg_temp.u(805), pg_temp.u(323), 'triage_approval', 'approval', 'Read the judgment of the agent. Approve the task to let it run, or reject it with a reason to cancel it.', '{approve,reject}', pg_temp.ago(60*24*7), 'answered', 'reject', pg_temp.u(102), pg_temp.ago(60*24*7 + 60)),
(pg_temp.u(806), pg_temp.u(322), 'answers', 'answers', 'Answer the questions of the agent.', '{answered}', pg_temp.ago(60*24*5 - 10), 'canceled', NULL, NULL, pg_temp.ago(60*24*5)),
(pg_temp.u(807), pg_temp.u(322), 'answers', 'answers', 'Answer the questions of the agent.', '{answered}', pg_temp.ago(60*24*4 + 100), 'answered', 'answered', pg_temp.u(103), pg_temp.ago(60*24*4 + 200)),
(pg_temp.u(808), pg_temp.u(343), 'concept_approval', 'approval', 'Read the concept in the description. Approve it, or reject it with a comment to get a new concept. After the approval the text is final, and a change is a new concept task.', '{approve,reject}', NULL, NULL, NULL, NULL, pg_temp.ago(50));

INSERT INTO human_request_questions (request_id, question_id, "position", title, body, recommended, kind, options, recommended_options) VALUES
(pg_temp.u(802), 'q1', 0, 'Which organizations?', 'One list of logins today. Should each organization have its own list?', 'The lists differ in what a person may do.', 'single', '[{"label":"One list"},{"label":"One list for each organization","description":"A person is in one list only."}]'::jsonb, '{"One list for each organization"}'),
(pg_temp.u(802), 'q2', 1, 'Which checks?', 'Which checks must pass before the change is merged?', 'All three.', 'multiple', '[{"label":"Tests"},{"label":"Lint"},{"label":"Migration test"}]'::jsonb, '{Tests,Lint,"Migration test"}'),
(pg_temp.u(802), 'q3', 2, 'Anything else?', 'Free text.', 'No.', 'text', '[]'::jsonb, '{}'),
(pg_temp.u(807), 'q1', 0, 'Welche Schriftgröße?', 'Die Überschrift soll größer werden. Wie groß?', '24 px.', 'text', '[]'::jsonb, '{}');

-- Checks ----------------------------------------------------------------------------------------------------------------------

INSERT INTO checks (id, task_id, runner_id, step_key, action, state, timeout_seconds, outcome, detail, finished_at, created_at, sent_at) VALUES
(pg_temp.u(901), pg_temp.u(310), pg_temp.u(401), 'ci', 'wait_for_ci', 'pending', 3600, NULL, NULL, NULL, pg_temp.ago(14), pg_temp.ago(14)),
(pg_temp.u(902), pg_temp.u(328), pg_temp.u(401), 'wait_for_merge', 'wait_for_merge', 'pending', 604800, NULL, NULL, NULL, pg_temp.ago(60*20), pg_temp.ago(60*20)),
(pg_temp.u(903), pg_temp.u(321), pg_temp.u(401), 'ci', 'wait_for_ci', 'finished', 3600, 'failed', 'The job test failed: TestCreateTaskKeepsNumbers.', pg_temp.ago(60*24*6 + 200), pg_temp.ago(60*24*6 + 260), pg_temp.ago(60*24*6 + 260)),
(pg_temp.u(904), pg_temp.u(321), pg_temp.u(401), 'ci', 'wait_for_ci', 'finished', 3600, 'ok', 'All 12 jobs passed.', pg_temp.ago(60*24*5 + 100), pg_temp.ago(60*24*5 + 130), pg_temp.ago(60*24*5 + 130)),
(pg_temp.u(905), pg_temp.u(321), pg_temp.u(401), 'merge', 'merge_pull_request', 'finished', 600, 'ok', 'The pull request was merged.', pg_temp.ago(60*24*5), pg_temp.ago(60*24*5 + 20), pg_temp.ago(60*24*5 + 20)),
(pg_temp.u(906), pg_temp.u(317), pg_temp.u(401), 'ci', 'wait_for_ci', 'finished', 3600, 'timeout', 'No status was reported in 3600 seconds.', pg_temp.ago(60*10), pg_temp.ago(60*11), pg_temp.ago(60*11)),
(pg_temp.u(907), pg_temp.u(318), pg_temp.u(401), 'ci', 'wait_for_ci', 'finished', 3600, 'error', 'GitHub answered 502 for the pull request.', pg_temp.ago(60*11), pg_temp.ago(60*11 + 5), pg_temp.ago(60*11 + 5)),
(pg_temp.u(908), pg_temp.u(315), pg_temp.u(401), 'ci', 'wait_for_ci', 'canceled', 3600, NULL, NULL, NULL, pg_temp.ago(60*10), pg_temp.ago(60*10)),
(pg_temp.u(909), pg_temp.u(329), pg_temp.u(401), 'wait_for_merge', 'wait_for_merge', 'finished', 604800, 'ok', 'Anna merged the pull request.', pg_temp.ago(60*24*6), pg_temp.ago(60*24*7), pg_temp.ago(60*24*7));

-- The changed lines of the merged pull requests of the two merge checks.
UPDATE checks c SET merged_pull_request_url = t.pull_request_url, lines_added = v.added, lines_removed = v.removed
FROM (VALUES (pg_temp.u(905), 214, 38), (pg_temp.u(909), 96, 12)) AS v(id, added, removed), tasks t
WHERE c.id = v.id AND t.id = c.task_id;

-- Comments ----------------------------------------------------------------------------------------------------------------------

INSERT INTO comments (task_id, kind, user_id, step_key, step_name, outcome, run_id, body, code, created_at) VALUES
(pg_temp.u(321), 'system', NULL, NULL, NULL, NULL, NULL, 'The task was created.', 'task_created', pg_temp.ago(60*24*9)),
(pg_temp.u(301), 'system', NULL, NULL, NULL, NULL, NULL, '#' || (SELECT number FROM tasks WHERE id = pg_temp.u(327)) || E': Mail template of the weekly summary\n\nThe route that sends the summary has no limit either.', 'reported_again', pg_temp.ago(60*24*2)),
(pg_temp.u(321), 'result', NULL, 'research', 'Research', 'no_questions', pg_temp.u(603), 'I read the code of the list and the table. No open questions: the field can be filled from the state change.', NULL, pg_temp.ago(60*24*9 - 12)),
(pg_temp.u(321), 'result', NULL, 'plan', 'Plan', 'planned', pg_temp.u(604), E'## Plan\n\n1. Add the column `closed_at` with a migration that does not lock.\n2. Fill it in the same transaction as the state change.\n3. Return it in the list.\n\n## Assumptions\n- Old tasks stay empty.', NULL, pg_temp.ago(60*24*8 - 25)),
(pg_temp.u(321), 'response', pg_temp.u(101), 'plan_approval', 'Plan approval', 'approve', NULL, 'Looks good. Please keep the old rows empty.', NULL, pg_temp.ago(60*24*7 + 40)),
(pg_temp.u(321), 'result', NULL, 'implement', 'Implement', 'implemented', pg_temp.u(605), 'Done. The migration adds the column without a default. The tests cover the list and the change of state.', NULL, pg_temp.ago(60*24*7 - 55)),
(pg_temp.u(321), 'result', NULL, 'review', 'Review', 'changes_requested', pg_temp.u(606), 'The state change writes the time twice. Write it once.', NULL, pg_temp.ago(60*24*6 - 9)),
(pg_temp.u(321), 'system', NULL, 'implement', 'Implement', NULL, NULL, 'The step Implement runs again: the review asked for a change.', 'run_repeated', pg_temp.ago(60*24*6 - 10)),
(pg_temp.u(321), 'system', NULL, 'review', 'Review', NULL, NULL, 'the runner shut down', 'run_interrupted', pg_temp.ago(60*24*5 + 420)),
(pg_temp.u(321), 'comment', pg_temp.u(101), NULL, NULL, NULL, NULL, 'Thanks. The second pull request is the clean one.', NULL, pg_temp.ago(60*24*5 + 400)),
(pg_temp.u(321), 'result', NULL, 'review', 'Review', 'approved', pg_temp.u(607), 'The time is written once. Approved.', NULL, pg_temp.ago(60*24*5 + 291)),
(pg_temp.u(321), 'system', NULL, 'merge', 'Merge', NULL, NULL, 'The pull request https://github.com/example-org/demo-api/pull/412 was merged.', NULL, pg_temp.ago(60*24*5)),
(pg_temp.u(324), 'system', NULL, NULL, NULL, NULL, NULL, 'The agent suggested this task while it worked on #321.', 'suggestion_task', pg_temp.ago(60*24*5)),
(pg_temp.u(312), 'system', NULL, 'implement', 'Implement', NULL, NULL, 'runner-refused', 'work_kept_on_runner', pg_temp.ago(60*5 - 2)),
(pg_temp.u(312), 'result', NULL, 'implement', 'Implement', NULL, pg_temp.u(611), 'The run failed before it wrote a result.', NULL, pg_temp.ago(60*5 - 4)),
(pg_temp.u(312), 'system', NULL, 'implement', 'Implement', NULL, NULL, 'The task needs attention: the run failed.', 'needs_attention.run_failed', pg_temp.ago(60*4)),
(pg_temp.u(312), 'comment', pg_temp.u(101), NULL, NULL, NULL, NULL, 'The module path changed upstream. I will open the settings and give it a hint.', NULL, pg_temp.ago(60*3)),
(pg_temp.u(313), 'result', NULL, 'review', 'Review', 'changes_requested', pg_temp.u(610), 'The same finding as before: the error of the query is dropped.', NULL, pg_temp.ago(60*20 - 8)),
(pg_temp.u(313), 'system', NULL, 'review', 'Review', NULL, NULL, 'The task needs attention: the step Review ran 5 times.', 'needs_attention.visit_limit', pg_temp.ago(60*6)),
(pg_temp.u(319), 'result', NULL, 'implement', 'Implement', 'blocked', pg_temp.u(620), E'Ich kann das Repository der Kartendaten nicht lesen.\n\nBitte den Zugriff für den Account freigeben: Gelesen werden muss `data/straßen.geojson`.', NULL, pg_temp.ago(60*3 + 50)),
(pg_temp.u(319), 'system', NULL, 'implement', 'Implement', NULL, NULL, 'The task needs attention: the agent is blocked.', 'needs_attention.agent_blocked', pg_temp.ago(60*3)),
(pg_temp.u(319), 'response', pg_temp.u(103), 'implement', 'Implement', NULL, NULL, 'Zugriff ist freigegeben. Bitte weiter.', NULL, pg_temp.ago(60*2)),
(pg_temp.u(320), 'system', NULL, 'implement', 'Implement', NULL, NULL, 'The account google-lab reached its limit. The task waits until the quota is back.', 'usage_limit', pg_temp.ago(60*2)),
(pg_temp.u(322), 'comment', pg_temp.u(103), NULL, NULL, NULL, NULL, 'Bitte auch den Samstag zeigen: „Sa geschlossen“.', NULL, pg_temp.ago(60*24*4 + 150)),
(pg_temp.u(322), 'result', NULL, 'implement', 'Implement', 'implemented', pg_temp.u(608), 'Die Öffnungszeiten stehen unter dem Namen des Büros. Der Samstag ist als „geschlossen“ markiert.', NULL, pg_temp.ago(60*24*4 - 31)),
(pg_temp.u(323), 'result', NULL, 'triage', 'Triage', 'judged', NULL, 'This is a rewrite of the whole API. It does not fit one task.', NULL, pg_temp.ago(60*24*7 + 70)),
(pg_temp.u(323), 'response', pg_temp.u(102), 'triage_approval', 'Triage approval', 'reject', NULL, 'Not now.', NULL, pg_temp.ago(60*24*7)),
(pg_temp.u(308), 'result', NULL, 'plan', 'Plan', 'planned', NULL, E'## Plan\n\nMove the cleanup into a goroutine that starts with the server and stops with it.\n\n## Assumptions\n- The interval stays 10 minutes.', NULL, pg_temp.ago(185)),
(pg_temp.u(326), 'result', NULL, 'triage', 'Triage', 'judged', NULL, 'The rule is missing in the prompt of the review. It is cheap to add.', NULL, pg_temp.ago(305)),
(pg_temp.u(332), 'comment', pg_temp.u(104), NULL, NULL, NULL, NULL, repeat('A comment that is long on purpose, to see how the thread wraps lines and keeps its shape. ', 6), NULL, pg_temp.ago(60*24*5)),
(pg_temp.u(332), 'system', NULL, NULL, NULL, NULL, NULL, 'The step Plan was changed in the workflow while the task waited.', 'step_changed', pg_temp.ago(60*24*5 + 20)),
(pg_temp.u(328), 'system', NULL, 'wait_for_merge', 'Wait for merge', NULL, NULL, 'The pull request https://github.com/example-org/shop-frontend/pull/81 waits for a person to merge it.', NULL, pg_temp.ago(60*20));

-- A usage limit moved this task, so its first runner keeps the work until the task ends.
INSERT INTO kept_workspaces (task_id, runner_id, created_at, updated_at) VALUES
(pg_temp.u(312), pg_temp.u(403), pg_temp.ago(60*5 - 2), pg_temp.ago(60*5 - 2));

-- Notifications ------------------------------------------------------------------------------------------------------------------

-- A secret a runner caught that nobody has closed yet.
INSERT INTO caught_secrets (id, source, name, runner_id, run_id, task_id, caught_at, created_at, updated_at) VALUES
(pg_temp.u(1301), 'variable', 'NPM_PUBLISH_TOKEN', pg_temp.u(401), pg_temp.u(604), pg_temp.u(321), pg_temp.ago(60*24*8 - 20), pg_temp.ago(60*24*8 - 20), pg_temp.ago(60*24*8 - 20));

INSERT INTO notifications (id, kind, reason, task_id, project_id, task_number, title, created_at, expanded_at) VALUES
(pg_temp.u(1101), 'needs_person', 'human_step', pg_temp.u(308), pg_temp.u(201), (SELECT number FROM tasks WHERE id = pg_temp.u(308)), 'Move the sign-in cleanup into its own job', pg_temp.ago(180), NULL),
(pg_temp.u(1102), 'needs_person', 'human_step', pg_temp.u(309), pg_temp.u(201), (SELECT number FROM tasks WHERE id = pg_temp.u(309)), 'Support more than one GitHub organization', pg_temp.ago(95), pg_temp.ago(60)),
(pg_temp.u(1103), 'needs_person', 'needs_attention', pg_temp.u(312), pg_temp.u(201), (SELECT number FROM tasks WHERE id = pg_temp.u(312)), 'Upgrade the PostgreSQL driver', pg_temp.ago(60*4), NULL),
(pg_temp.u(1104), 'done', NULL, pg_temp.u(322), pg_temp.u(203), (SELECT number FROM tasks WHERE id = pg_temp.u(322)), 'Öffnungszeiten der Büros anzeigen', pg_temp.ago(60*24*2), pg_temp.ago(60*24*2 - 5)),
(pg_temp.u(1105), 'done', NULL, pg_temp.u(321), pg_temp.u(201), (SELECT number FROM tasks WHERE id = pg_temp.u(321)), 'Add the field `closed_at` to the task list', pg_temp.ago(60*24*5), NULL);

UPDATE notifications SET audience = 'person';
UPDATE notifications SET level = 'important' WHERE kind = 'needs_person';

INSERT INTO notification_deliveries (notification_id, user_id, channel, push_subscription_id, status, attempts, next_attempt_at, last_attempt_at, last_error, delivered_at) VALUES
(pg_temp.u(1101), pg_temp.u(101), 'push', pg_temp.u(121), 'delivered', 1, pg_temp.ago(179), pg_temp.ago(179), NULL, pg_temp.ago(179)),
(pg_temp.u(1101), pg_temp.u(101), 'push', pg_temp.u(122), 'failed', 5, pg_temp.ago(60), pg_temp.ago(120), 'The push service answered 410: the subscription is gone.', NULL),
(pg_temp.u(1101), pg_temp.u(101), 'webhook', NULL, 'delivered', 1, pg_temp.ago(179), pg_temp.ago(179), NULL, pg_temp.ago(179)),
(pg_temp.u(1103), pg_temp.u(101), 'push', pg_temp.u(121), 'pending', 2, pg_temp.ahead(3), pg_temp.ago(1), 'The push service did not answer in time.', NULL),
(pg_temp.u(1103), pg_temp.u(101), 'webhook', NULL, 'failed', 3, pg_temp.ago(60*3), pg_temp.ago(60*3 + 30), 'The webhook answered 500.', NULL),
(pg_temp.u(1104), pg_temp.u(101), 'push', pg_temp.u(121), 'delivered', 1, pg_temp.ago(60*24*2), pg_temp.ago(60*24*2), NULL, pg_temp.ago(60*24*2));
-- Each of them had its turn.
UPDATE notification_deliveries SET released_at = created_at;

-- The messages of the start page and their sorting ------------------------------------------------------------------------------

INSERT INTO messages (id, body, created_by_user_id, state, attempts, action, task_id, comment, failure_detail, created_at, updated_at) VALUES
(pg_temp.u(1201), 'The footer shows the year 2025. Please fix it.', pg_temp.u(101), 'pending', 0, NULL, NULL, NULL, NULL, pg_temp.ago(1), pg_temp.ago(1)),
(pg_temp.u(1202), 'Show the cost of a task in its row of the list.', pg_temp.u(101), 'running', 1, NULL, NULL, NULL, NULL, pg_temp.ago(3), pg_temp.ago(2)),
(pg_temp.u(1203), 'Fix the typo in the README: "recieve" must be "receive".', pg_temp.u(101), 'sorted', 1, 'task', pg_temp.u(304), 'A small change in one file, filed as a task of the project demo-api.', NULL, pg_temp.ago(40), pg_temp.ago(38)),
(pg_temp.u(1204), 'I want a message on my phone when a task needs me.', pg_temp.u(101), 'sorted', 1, 'task', pg_temp.u(343), 'This needs a concept first, so I filed a concept task.', NULL, pg_temp.ago(60*3 + 2), pg_temp.ago(60*3)),
(pg_temp.u(1205), 'Can the file also carry the number of runs per project?', pg_temp.u(102), 'sorted', 1, 'task', pg_temp.u(304), 'Filed as a task.', NULL, pg_temp.ago(60*22 + 2), pg_temp.ago(60*22)),
(pg_temp.u(1206), 'Mach die Karte schneller: Straßennamen, Öffnungszeiten, Überschriften.', pg_temp.u(103), 'failed', 2, NULL, NULL, NULL, 'The agent ended without a result file.', pg_temp.ago(60*5), pg_temp.ago(60*5 - 10)),
(pg_temp.u(1207), 'Do something about it.', pg_temp.u(104), 'failed', 1, NULL, NULL, 'I cannot tell what "it" is. Please say which page or task you mean.', 'The agent could not sort the message.', pg_temp.ago(60*6), pg_temp.ago(60*6 - 5));

INSERT INTO sessions (id, message_id, step_key, step_name, runner_id, account, agent_type, model, ended, agent_session_id, created_at) VALUES
(pg_temp.u(530), pg_temp.u(1202), 'sort', 'Sort', pg_temp.u(401), 'team-anthropic', 'claude', 'sonnet', false, NULL, pg_temp.ago(2)),
(pg_temp.u(531), pg_temp.u(1203), 'sort', 'Sort', pg_temp.u(401), 'team-anthropic', 'claude', 'sonnet', true, NULL, pg_temp.ago(40)),
(pg_temp.u(532), pg_temp.u(1204), 'sort', 'Sort', pg_temp.u(401), 'team-anthropic', 'claude', 'sonnet', true, NULL, pg_temp.ago(60*3 + 1)),
(pg_temp.u(533), pg_temp.u(1205), 'sort', 'Sort', pg_temp.u(401), 'team-anthropic', 'claude', 'sonnet', true, NULL, pg_temp.ago(60*22 + 1)),
(pg_temp.u(534), pg_temp.u(1206), 'sort', 'Sort', pg_temp.u(404), 'team-anthropic', 'claude', 'sonnet', true, NULL, pg_temp.ago(60*5)),
(pg_temp.u(535), pg_temp.u(1207), 'sort', 'Sort', pg_temp.u(401), 'team-anthropic', 'claude', 'sonnet', true, NULL, pg_temp.ago(60*6));

INSERT INTO runs (id, session_id, attempt, state, outcome, failure, failure_detail, exit_code, started_at, ended_at, created_at, finished_received_at,
  usage_requests, usage_costed_requests, usage_input_tokens, usage_output_tokens, usage_cache_read_tokens, usage_cache_creation_tokens, usage_cost_micros, usage_models, account, family, skills_repository_url, skills_commit) VALUES
(pg_temp.u(630), pg_temp.u(530), 1, 'running', NULL, NULL, NULL, NULL, pg_temp.ago(2), NULL, pg_temp.ago(2), NULL, 1, 1, 3000, 200, 0, 0, 20000, '{claude-sonnet-5-5}', 'team-anthropic', 'anthropic', NULL, NULL),
(pg_temp.u(631), pg_temp.u(531), 1, 'succeeded', 'task', NULL, NULL, 0, pg_temp.ago(39), pg_temp.ago(38), pg_temp.ago(40), pg_temp.ago(38), 2, 2, 4000, 300, 0, 0, 30000, '{claude-sonnet-5-5}', 'team-anthropic', 'anthropic', NULL, NULL),
(pg_temp.u(632), pg_temp.u(532), 1, 'succeeded', 'chat', NULL, NULL, 0, pg_temp.ago(60*3 + 1), pg_temp.ago(60*3), pg_temp.ago(60*3 + 1), pg_temp.ago(60*3), 2, 2, 4200, 350, 0, 0, 32000, '{claude-sonnet-5-5}', 'team-anthropic', 'anthropic', NULL, NULL),
(pg_temp.u(633), pg_temp.u(533), 1, 'succeeded', 'continue', NULL, NULL, 0, pg_temp.ago(60*22 + 1), pg_temp.ago(60*22), pg_temp.ago(60*22 + 1), pg_temp.ago(60*22), 2, 2, 4400, 250, 0, 0, 31000, '{claude-sonnet-5-5}', 'team-anthropic', 'anthropic', NULL, NULL),
(pg_temp.u(634), pg_temp.u(534), 1, 'failed', NULL, 'no_result', 'The agent ended without a result file.', 0, pg_temp.ago(60*5), pg_temp.ago(60*5 - 4), pg_temp.ago(60*5), pg_temp.ago(60*5 - 4), 1, 1, 3000, 100, 0, 0, 15000, '{claude-sonnet-5-5}', 'team-anthropic', 'anthropic', NULL, NULL),
(pg_temp.u(635), pg_temp.u(535), 1, 'succeeded', 'blocked', NULL, NULL, 0, pg_temp.ago(60*6), pg_temp.ago(60*6 - 5), pg_temp.ago(60*6), pg_temp.ago(60*6 - 5), 1, 1, 2800, 150, 0, 0, 14000, '{claude-sonnet-5-5}', 'team-anthropic', 'anthropic', NULL, NULL);

UPDATE messages m SET run_id = r.id FROM (VALUES
  (pg_temp.u(1202), pg_temp.u(630)), (pg_temp.u(1203), pg_temp.u(631)), (pg_temp.u(1204), pg_temp.u(632)),
  (pg_temp.u(1205), pg_temp.u(633)), (pg_temp.u(1206), pg_temp.u(634)), (pg_temp.u(1207), pg_temp.u(635))
) AS r (message_id, id) WHERE m.id = r.message_id;

-- The conversation with the built-in orchestrator, which was on for a while ----------------------------------------------------

INSERT INTO orchestrator_turns (id, stage, state, attempts, comment, failure_detail, brief_bytes, notes, created_at, updated_at) VALUES
(pg_temp.u(1401), 'sort', 'done', 1, 'Filed the footer as a task and proposed a rule.', NULL, 4200,
 '{"now": ["The footer is filed as a task."], "decided": [], "open": ["Who decides the plan of the rate limit."]}', pg_temp.ago(60*4), pg_temp.ago(60*4 - 2)),
(pg_temp.u(1402), 'decide', 'done', 1, 'Asked how to go on with the plan.', NULL, 18400,
 '{"now": ["Two tasks wait for a person."], "decided": ["Typos are filed without a question."], "open": ["The plan of the export waits for an answer."]}', pg_temp.ago(60*3), pg_temp.ago(60*3 - 4)),
(pg_temp.u(1404), 'decide', 'done', 1, 'Asked three models about the rate limit.', NULL, 16800,
 '{"now": ["A round of opinions runs."], "decided": [], "open": []}', pg_temp.ago(121), pg_temp.ago(120)),
(pg_temp.u(1405), 'decide', 'done', 1, 'Answered with the round of opinions.', NULL, 19100,
 '{"now": ["The setting of the rate limit waits for a person."], "decided": [], "open": []}', pg_temp.ago(100), pg_temp.ago(99)),
(pg_temp.u(1403), 'decide', 'failed', 2, NULL, 'The agent ended without a result file.', 12100, NULL, pg_temp.ago(60), pg_temp.ago(60 - 8));

INSERT INTO orchestrator_messages (id, author, user_id, turn_id, body, created_at, updated_at) VALUES
(pg_temp.u(1201), 'person', pg_temp.u(101), NULL, 'The footer shows the year 2025. Please fix it, and file small fixes like this without asking me.', pg_temp.ago(60*4 + 1), pg_temp.ago(60*4 + 1)),
(pg_temp.u(1202), 'orchestrator', NULL, pg_temp.u(1401), 'I filed it as a task. Should small fixes always be filed without a question? I proposed that as a rule.', pg_temp.ago(60*4 - 2), pg_temp.ago(60*4 - 2)),
(pg_temp.u(1203), 'orchestrator', NULL, pg_temp.u(1402), 'The plan of one task waits. Mach die Entscheidung: Straßennamen zuerst, oder die Öffnungszeiten?', pg_temp.ago(60*3 - 4), pg_temp.ago(60*3 - 4)),
(pg_temp.u(1204), 'person', pg_temp.u(101), NULL, 'Discuss with opus, sonnet and haiku how the rate limit of the public API should count.', pg_temp.ago(122), pg_temp.ago(122)),
(pg_temp.u(1205), 'orchestrator', NULL, pg_temp.u(1405), E'Sonnet wants to count per address and route and to make the number a setting. Opus prefers one fixed number per address.\n\nRecommendation: limit the routes without a sign-in per address, answer 429 with Retry-After and make the number a setting with 60 as its default.\n\nTo decide: is the number of requests a minute a setting or fixed? Haiku was left out, every account was at a limit.', pg_temp.ago(99), pg_temp.ago(99));

INSERT INTO orchestrator_events (kind, message_id, dedupe, due_at, turn_id, state, created_at, updated_at) VALUES
('message', pg_temp.u(1201), 'message:1201', pg_temp.ago(60*4 + 1), pg_temp.u(1401), 'done', pg_temp.ago(60*4 + 1), pg_temp.ago(60*4)),
('message', pg_temp.u(1204), 'message:1204', pg_temp.ago(122), pg_temp.u(1404), 'done', pg_temp.ago(122), pg_temp.ago(120));

INSERT INTO orchestrator_turn_actions (turn_id, position, message_id, action, state, detail, task_id, created_at, updated_at) VALUES
(pg_temp.u(1401), 0, pg_temp.u(1201), '{"operation": "createTask", "reason": "Asked for in the message.", "body": {"title": "Fix the year in the footer"}}', 'done', NULL, pg_temp.u(304), pg_temp.ago(60*4), pg_temp.ago(60*4)),
(pg_temp.u(1401), 1, pg_temp.u(1201), '{"operation": "createOrchestratorRule", "reason": "Asked for in the message.", "body": {"text": "File small fixes without a question."}}', 'proposed', NULL, NULL, pg_temp.ago(60*4), pg_temp.ago(60*4)),
(pg_temp.u(1402), 0, NULL, '{"operation": "retryTask", "reason": "The run failed once."}', 'refused', 'Only a task that needs attention can be tried again.', pg_temp.u(304), pg_temp.ago(60*3), pg_temp.ago(60*3));

INSERT INTO orchestrator_questions (id, message_id, kind, title, body, options, recommended, task_ids, commands, expected, state, created_at, updated_at) VALUES
(pg_temp.u(1451), pg_temp.u(1203), 'question', 'Approve the plan of the task?', 'The plan changes one file and adds a test.',
 '[{"label": "Approve the plan", "description": "The agent implements it."}, {"label": "Ask for a new plan", "description": "The agent plans again."}]', 0,
 ARRAY[pg_temp.u(308)], '[]', '', 'open', pg_temp.ago(60*3 - 4), pg_temp.ago(60*3 - 4)),
(pg_temp.u(1452), pg_temp.u(1203), 'card', 'Sign in the runner that lost its token', 'Run these on the host of the runner, then answer here.',
 '[]', NULL, '{}', '["sudo systemctl stop windkraft-runner@example-runner-with-a-long-name-that-has-no-break.service", "claude login"]', 'The page of the runner shows it as signed in.', 'open', pg_temp.ago(60*3 - 4), pg_temp.ago(60*3 - 4));

INSERT INTO orchestrator_question_effects (question_id, option_index, task_id, request_id, response) VALUES
(pg_temp.u(1451), 0, pg_temp.u(308), pg_temp.u(801), '{"outcome": "approve"}');

INSERT INTO orchestrator_rules (text, project_id, enabled, created_at, updated_at) VALUES
('Never start a run of a public project after 22:00.', NULL, true, pg_temp.ago(60*24*3), pg_temp.ago(60*24*3)),
('Regeln dürfen lang sein: Änderungen an der Überschrift und den Öffnungszeiten immer als eigene Aufgabe anlegen.', pg_temp.u(201), false, pg_temp.ago(60*24*2), pg_temp.ago(60*24*2));

INSERT INTO orchestrator_times (at, note, turn_id) VALUES
(pg_temp.ahead(60*20), 'Look at the release again.', pg_temp.u(1402));

INSERT INTO orchestrator_release_marks (project_id, release, open_tasks, noted) VALUES
(pg_temp.u(201), '1.2.0', '', true);

-- Several models give their view on a task --------------------------------------------------------------------------------

INSERT INTO opinion_rounds (id, task_id, by_orchestrator, state, stage, subject, agreed, disputed, recommendation, decision, finished_at, created_at, updated_at) VALUES
(pg_temp.u(1301), pg_temp.u(301), true, 'done', 'recommendation', 'Task #1: Add rate limiting to the public API',
 '["Answer 429 with a Retry-After header.", "Count in the process first, no shared store."]',
 '[{"id": "p1", "statement": "The limit counts per client address.", "positions": [{"number": 1, "position": "Per address is enough for the routes without a sign-in.", "reaction": "disagree", "reason": "Offices behind one address are the exception, and the limit is generous for them."}, {"number": 2, "position": "Count per address and route, or one noisy route blocks the others.", "reaction": "open", "reason": "It depends on how often the health route is polled."}]}, {"id": "p2", "statement": "The limit needs a setting.", "positions": [{"number": 1, "position": "A fixed 60 a minute is simpler.", "reaction": "disagree", "reason": "Nothing shows that 60 fits every installation."}, {"number": 2, "position": "Every installation needs its own number.", "reaction": "agree", "reason": "Load differs between installations."}]}]',
 'Limit the routes without a sign-in per address, answer 429 with Retry-After and make the number a setting with 60 as its default.',
 'Whether the number of requests a minute is a setting or fixed.', pg_temp.ago(100), pg_temp.ago(120), pg_temp.ago(100));

-- The round was asked for in the conversation: the action under that message and
-- the event that woke the turn which answered.
INSERT INTO orchestrator_log (id, source, key, operation, task_id, request, dedupe, result, reason, state, created_at, updated_at) VALUES
(pg_temp.u(1461), 'built_in', 'opinions', 'requestTaskOpinions', pg_temp.u(301), '{"models": [{"provider": "claude", "model": "opus"}, {"provider": "claude", "model": "sonnet"}, {"provider": "claude", "model": "haiku"}]}',
 '\x1461', jsonb_build_object('round_id', pg_temp.u(1301)), 'A person asked for it.', 'done', pg_temp.ago(120), pg_temp.ago(120));

INSERT INTO orchestrator_turn_actions (turn_id, position, message_id, action, state, detail, task_id, entry_id, created_at, updated_at) VALUES
(pg_temp.u(1404), 0, pg_temp.u(1204), '{"operation": "requestTaskOpinions", "reason": "A person asked for it."}', 'done', NULL, pg_temp.u(301), pg_temp.u(1461), pg_temp.ago(120), pg_temp.ago(120));

INSERT INTO orchestrator_events (kind, task_id, opinion_round_id, dedupe, due_at, turn_id, state, created_at, updated_at) VALUES
('round_ended', pg_temp.u(301), pg_temp.u(1301), 'round_ended:1301', pg_temp.ago(100), pg_temp.u(1405), 'done', pg_temp.ago(100), pg_temp.ago(99));

-- One run for each of these turns, with what it used.
INSERT INTO sessions (id, orchestrator_turn_id, step_key, step_name, runner_id, account, agent_type, model, ended, created_at) VALUES
(pg_temp.u(571), pg_temp.u(1401), 'orchestrator', 'Orchestrator', pg_temp.u(401), 'team-anthropic', 'claude', 'sonnet', true, pg_temp.ago(60*4)),
(pg_temp.u(572), pg_temp.u(1402), 'orchestrator', 'Orchestrator', pg_temp.u(401), 'team-anthropic', 'claude', 'opus', true, pg_temp.ago(60*3)),
(pg_temp.u(574), pg_temp.u(1404), 'orchestrator', 'Orchestrator', pg_temp.u(401), 'team-anthropic', 'claude', 'opus', true, pg_temp.ago(121)),
(pg_temp.u(575), pg_temp.u(1405), 'orchestrator', 'Orchestrator', pg_temp.u(401), 'team-anthropic', 'claude', 'opus', true, pg_temp.ago(100));

INSERT INTO runs (id, session_id, attempt, state, started_at, ended_at, created_at, finished_received_at,
  usage_requests, usage_costed_requests, usage_input_tokens, usage_output_tokens, usage_cache_read_tokens, usage_cache_creation_tokens, usage_cost_micros, usage_models, account, family)
SELECT pg_temp.u(h.run), pg_temp.u(h.session), 1, 'succeeded', pg_temp.ago(h.since), pg_temp.ago(h.since - 2), pg_temp.ago(h.since), pg_temp.ago(h.since - 2),
       1, 1, h.input, h.output, h.cache_read, h.cache_write, h.cost, ARRAY[h.model], 'team-anthropic', 'anthropic'
FROM (VALUES
(691, 571, 60*4, 4200, 900, 18000, 3000, 41000, 'claude-sonnet-5-5'),
(692, 572, 60*3, 18400, 2600, 96000, 11000, 420000, 'claude-opus-5-5'),
(694, 574, 121, 16800, 1400, 88000, 9000, 350000, 'claude-opus-5-5'),
(695, 575, 100, 19100, 2100, 104000, 8000, 390000, 'claude-opus-5-5')
) AS h(run, session, since, input, output, cache_read, cache_write, cost, model);
INSERT INTO usage_events (run_id, request_id, model, input_tokens, output_tokens, cache_read_tokens, cache_creation_tokens, cost_micros, duration_ms, query_source, speed, occurred_at)
SELECT r.id, 'req_turn', r.usage_models[1], r.usage_input_tokens, r.usage_output_tokens, r.usage_cache_read_tokens, r.usage_cache_creation_tokens,
       r.usage_cost_micros, 4000, 'main', '', r.started_at
FROM runs r JOIN sessions s ON s.id = r.session_id
WHERE s.orchestrator_turn_id IS NOT NULL;

-- What else it did, so the statistics have every kind of decision: alone,
-- accepted, accepted and then taken back, declined and passed on.
INSERT INTO orchestrator_log (id, source, key, operation, task_id, request, dedupe, reason, state, decided_by, decided_at, answered_at, comment, created_at, updated_at) VALUES
(pg_temp.u(1462), 'built_in', 'tasks', 'createTask', pg_temp.u(304), '{"title": "Fix the year in the footer"}', '\x1462', 'Asked for in the message.', 'done',
 NULL, NULL, NULL, NULL, pg_temp.ago(60*4), pg_temp.ago(60*4)),
(pg_temp.u(1463), 'built_in', 'plan', 'respondToTask', pg_temp.u(321), '{"outcome": "approve"}', '\x1463', 'The plan changes one file and adds a test.', 'done',
 pg_temp.u(101), pg_temp.ago(60*3 - 25), pg_temp.ago(60*3 - 25), NULL, pg_temp.ago(60*3), pg_temp.ago(60*3 - 25)),
(pg_temp.u(1464), 'built_in', 'tasks', 'updateTask', pg_temp.u(304), '{"priority": "urgent"}', '\x1464', 'The footer is on every page.', 'taken_back',
 pg_temp.u(101), pg_temp.ago(90), pg_temp.ago(150), 'A typo can wait.', pg_temp.ago(160), pg_temp.ago(90)),
(pg_temp.u(1465), 'built_in', 'cancel', 'cancelTask', pg_temp.u(301), '{"reason": "not_wanted"}', '\x1465', 'Nobody asked for it since it was filed.', 'declined',
 pg_temp.u(101), pg_temp.ago(70), pg_temp.ago(70), 'Keep it.', pg_temp.ago(110), pg_temp.ago(70)),
(pg_temp.u(1466), 'built_in', 'pass_on', 'passOnTask', pg_temp.u(321), '{"reason": "Only a person can grant the access."}', '\x1466', 'Only a person can grant the access.', 'done',
 NULL, NULL, NULL, NULL, pg_temp.ago(60*3 + 30), pg_temp.ago(60*3 + 30));

-- A question of the conversation that was answered.
INSERT INTO orchestrator_questions (id, message_id, kind, title, body, state, answered_by, created_at, updated_at) VALUES
(pg_temp.u(1453), pg_temp.u(1202), 'question', 'File small fixes without a question?', 'This would become a rule.', 'answered', pg_temp.u(101),
 pg_temp.ago(60*4 - 2), pg_temp.ago(60*4 - 14));

INSERT INTO opinion_jobs (id, round_id, kind, number, choice, state, left_out, attempts, result, failure_detail, waiting_since, created_at, updated_at) VALUES
(pg_temp.u(1311), pg_temp.u(1301), 'opinion', 1, '{"provider": "claude", "model": "opus"}', 'succeeded', NULL, 1, '{"outcome": "opinion", "comment": "I would do it.\n\n- Limit the routes without a sign-in only.\n- Answer `429` with `Retry-After`.\n- One fixed number is enough to start."}', NULL, pg_temp.ago(120), pg_temp.ago(120), pg_temp.ago(100)),
(pg_temp.u(1312), pg_temp.u(1301), 'opinion', 2, '{"provider": "claude", "model": "sonnet"}', 'succeeded', NULL, 1, '{"outcome": "opinion", "comment": "Do it, but count per address **and** route, and make the number a setting."}', NULL, pg_temp.ago(120), pg_temp.ago(120), pg_temp.ago(100)),
(pg_temp.u(1313), pg_temp.u(1301), 'opinion', 3, '{"provider": "claude", "model": "haiku"}', 'left_out', 'limit', 0, NULL, 'Every account that could run the model is at a limit.', pg_temp.ago(120), pg_temp.ago(120), pg_temp.ago(100)),
(pg_temp.u(1314), pg_temp.u(1301), 'summary', 0, NULL, 'succeeded', NULL, 1, '{"outcome": "summary", "comment": "Read both."}', NULL, pg_temp.ago(120), pg_temp.ago(120), pg_temp.ago(100)),
(pg_temp.u(1315), pg_temp.u(1301), 'reaction', 1, '{"provider": "claude", "model": "opus"}', 'succeeded', NULL, 1, '{"outcome": "reactions", "comment": "Reacted."}', NULL, pg_temp.ago(120), pg_temp.ago(120), pg_temp.ago(100)),
(pg_temp.u(1316), pg_temp.u(1301), 'reaction', 2, '{"provider": "claude", "model": "sonnet"}', 'succeeded', NULL, 1, '{"outcome": "reactions", "comment": "Reacted."}', NULL, pg_temp.ago(120), pg_temp.ago(120), pg_temp.ago(100)),
(pg_temp.u(1317), pg_temp.u(1301), 'recommendation', 0, NULL, 'succeeded', NULL, 1, '{"outcome": "recommendation", "comment": "Done."}', NULL, pg_temp.ago(120), pg_temp.ago(120), pg_temp.ago(100));

INSERT INTO sessions (id, opinion_job_id, step_key, step_name, runner_id, account, agent_type, model, ended, agent_session_id, created_at) VALUES
(pg_temp.u(540), pg_temp.u(1311), 'opinion', 'Opinion', pg_temp.u(401), 'team-anthropic', 'claude', 'opus', true, NULL, pg_temp.ago(119)),
(pg_temp.u(541), pg_temp.u(1312), 'opinion', 'Opinion', pg_temp.u(401), 'team-anthropic', 'claude', 'sonnet', true, NULL, pg_temp.ago(119)),
(pg_temp.u(542), pg_temp.u(1314), 'opinion_summary', 'Opinion summary', pg_temp.u(401), 'team-anthropic', 'claude', 'opus', true, NULL, pg_temp.ago(112)),
(pg_temp.u(543), pg_temp.u(1315), 'opinion_reaction', 'Opinion reaction', pg_temp.u(401), 'team-anthropic', 'claude', 'opus', true, NULL, pg_temp.ago(108)),
(pg_temp.u(544), pg_temp.u(1316), 'opinion_reaction', 'Opinion reaction', pg_temp.u(401), 'team-anthropic', 'claude', 'sonnet', true, NULL, pg_temp.ago(108)),
(pg_temp.u(545), pg_temp.u(1317), 'opinion_recommendation', 'Opinion recommendation', pg_temp.u(401), 'team-anthropic', 'claude', 'opus', true, NULL, pg_temp.ago(104));

INSERT INTO runs (id, session_id, attempt, state, outcome, exit_code, started_at, ended_at, created_at, finished_received_at,
  usage_requests, usage_costed_requests, usage_input_tokens, usage_output_tokens, usage_cache_read_tokens, usage_cache_creation_tokens, usage_cost_micros, usage_models, account, family) VALUES
(pg_temp.u(640), pg_temp.u(540), 1, 'succeeded', 'opinion', 0, pg_temp.ago(119), pg_temp.ago(113), pg_temp.ago(119), pg_temp.ago(113), 3, 3, 20500, 2050, 82000, 10250, 410000, '{claude-opus-5-5}', 'team-anthropic', 'anthropic'),
(pg_temp.u(641), pg_temp.u(541), 1, 'succeeded', 'opinion', 0, pg_temp.ago(119), pg_temp.ago(115), pg_temp.ago(119), pg_temp.ago(115), 3, 3, 9000, 900, 36000, 4500, 180000, '{claude-sonnet-5-5}', 'team-anthropic', 'anthropic'),
(pg_temp.u(642), pg_temp.u(542), 1, 'succeeded', 'summary', 0, pg_temp.ago(112), pg_temp.ago(109), pg_temp.ago(112), pg_temp.ago(109), 3, 3, 11000, 1100, 44000, 5500, 220000, '{claude-opus-5-5}', 'team-anthropic', 'anthropic'),
(pg_temp.u(643), pg_temp.u(543), 1, 'succeeded', 'reactions', 0, pg_temp.ago(108), pg_temp.ago(106), pg_temp.ago(108), pg_temp.ago(106), 3, 3, 4500, 450, 18000, 2250, 90000, '{claude-opus-5-5}', 'team-anthropic', 'anthropic'),
(pg_temp.u(644), pg_temp.u(544), 1, 'succeeded', 'reactions', 0, pg_temp.ago(108), pg_temp.ago(105), pg_temp.ago(108), pg_temp.ago(105), 3, 3, 2000, 200, 8000, 1000, 40000, '{claude-sonnet-5-5}', 'team-anthropic', 'anthropic'),
(pg_temp.u(645), pg_temp.u(545), 1, 'succeeded', 'recommendation', 0, pg_temp.ago(104), pg_temp.ago(100), pg_temp.ago(104), pg_temp.ago(100), 3, 3, 7500, 750, 30000, 3750, 150000, '{claude-opus-5-5}', 'team-anthropic', 'anthropic');

UPDATE opinion_jobs j SET run_id = r.id FROM (VALUES
  (pg_temp.u(1311), pg_temp.u(640)), (pg_temp.u(1312), pg_temp.u(641)), (pg_temp.u(1314), pg_temp.u(642)), (pg_temp.u(1315), pg_temp.u(643)), (pg_temp.u(1316), pg_temp.u(644)), (pg_temp.u(1317), pg_temp.u(645))
) AS r (job_id, id) WHERE j.id = r.job_id;

-- The round that started by itself for the concept that waits for its approval.
INSERT INTO opinion_rounds (id, task_id, text_sha256, state, stage, subject, agreed, disputed, recommendation, decision, finished_at, created_at, updated_at)
SELECT pg_temp.u(1302), t.id, encode(sha256(convert_to(t.description, 'UTF8')), 'hex'), 'done', 'summary', 'Task: ' || t.title,
  '["A key of its own for each partner is the right cut.", "Revoking a key must take effect at once."]', '[]',
  'Approve the concept. Say in it that a key is shown once, when it is created.',
  'Whether a key may stay valid without an end.', pg_temp.ago(40), pg_temp.ago(50), pg_temp.ago(40)
FROM tasks t WHERE t.id = pg_temp.u(343);

INSERT INTO opinion_jobs (id, round_id, kind, number, choice, state, attempts, result, waiting_since, created_at, updated_at) VALUES
(pg_temp.u(1321), pg_temp.u(1302), 'opinion', 1, '{"provider": "claude", "model": "opus"}', 'succeeded', 1, '{"outcome": "opinion", "comment": "The concept holds. Show a key only once, when it is created."}', pg_temp.ago(50), pg_temp.ago(50), pg_temp.ago(44)),
(pg_temp.u(1322), pg_temp.u(1302), 'opinion', 2, '{"provider": "claude", "model": "sonnet"}', 'succeeded', 1, '{"outcome": "opinion", "comment": "I would build it. A key without an end is a risk worth naming."}', pg_temp.ago(50), pg_temp.ago(50), pg_temp.ago(45)),
(pg_temp.u(1323), pg_temp.u(1302), 'summary', 0, NULL, 'succeeded', 1, '{"outcome": "summary", "comment": "Both would build it."}', pg_temp.ago(44), pg_temp.ago(44), pg_temp.ago(40));

INSERT INTO sessions (id, opinion_job_id, step_key, step_name, runner_id, account, agent_type, model, ended, created_at) VALUES
(pg_temp.u(546), pg_temp.u(1321), 'opinion', 'Opinion', pg_temp.u(401), 'team-anthropic', 'claude', 'opus', true, pg_temp.ago(49)),
(pg_temp.u(547), pg_temp.u(1322), 'opinion', 'Opinion', pg_temp.u(401), 'team-anthropic', 'claude', 'sonnet', true, pg_temp.ago(49)),
(pg_temp.u(548), pg_temp.u(1323), 'opinion_summary', 'Opinion summary', pg_temp.u(401), 'team-anthropic', 'claude', 'opus', true, pg_temp.ago(44));

INSERT INTO runs (id, session_id, attempt, state, outcome, exit_code, started_at, ended_at, created_at, finished_received_at,
  usage_requests, usage_costed_requests, usage_input_tokens, usage_output_tokens, usage_cache_read_tokens, usage_cache_creation_tokens, usage_cost_micros, usage_models, account, family) VALUES
(pg_temp.u(646), pg_temp.u(546), 1, 'succeeded', 'opinion', 0, pg_temp.ago(49), pg_temp.ago(44), pg_temp.ago(49), pg_temp.ago(44), 3, 3, 12000, 1200, 48000, 6000, 240000, '{claude-opus-5-5}', 'team-anthropic', 'anthropic'),
(pg_temp.u(647), pg_temp.u(547), 1, 'succeeded', 'opinion', 0, pg_temp.ago(49), pg_temp.ago(45), pg_temp.ago(49), pg_temp.ago(45), 3, 3, 8000, 800, 32000, 4000, 160000, '{claude-sonnet-5-5}', 'team-anthropic', 'anthropic'),
(pg_temp.u(648), pg_temp.u(548), 1, 'succeeded', 'summary', 0, pg_temp.ago(44), pg_temp.ago(40), pg_temp.ago(44), pg_temp.ago(40), 3, 3, 9000, 900, 36000, 4500, 180000, '{claude-opus-5-5}', 'team-anthropic', 'anthropic');

UPDATE opinion_jobs j SET run_id = r.id FROM (VALUES
  (pg_temp.u(1321), pg_temp.u(646)), (pg_temp.u(1322), pg_temp.u(647)), (pg_temp.u(1323), pg_temp.u(648))
) AS r (job_id, id) WHERE j.id = r.job_id;

-- The usage review of the last week: its numbers, its run and its report. One proposal is a task.
INSERT INTO usage_reviews (id, state, scheduled_for, range_start, range_end, numbers, comment, attempts, waiting_since, finished_at, created_at, updated_at)
SELECT pg_temp.u(1501), 'done', d.due, d.due - interval '7 days', d.due, '{"from":"2026-01-01T06:00:00Z","to":"2026-01-08T06:00:00Z","totals":{"id":"totals","runs":214,"input_tokens":4820000,"output_tokens":482000,"cache_read_tokens":38560000,"cache_creation_tokens":4338000,"total_tokens":48200000,"cost_usd":96.4,"runs_without_usage":3,"requests":1900,"costed_requests":1900,"run_seconds":61200,"merged_pull_requests":18,"tokens_per_merged_pull_request":2677777,"merged_tasks_with_lines":15,"lines_added":9800,"lines_removed":2300,"tokens_of_merged_tasks":30250000,"tokens_per_changed_line":2500},"accounts":[{"id":"account:team-anthropic","runs":214,"input_tokens":4820000,"output_tokens":482000,"cache_read_tokens":38560000,"cache_creation_tokens":4338000,"total_tokens":48200000,"cost_usd":96.4,"name":"team-anthropic"}],"steps":[{"id":"step:implement","runs":70,"input_tokens":2700000,"output_tokens":270000,"cache_read_tokens":21600000,"cache_creation_tokens":2430000,"total_tokens":27000000,"cost_usd":54.0,"name":"Implement","tasks":41,"tokens_per_task":658536},{"id":"step:review","runs":61,"input_tokens":1200000,"output_tokens":120000,"cache_read_tokens":9600000,"cache_creation_tokens":1080000,"total_tokens":12000000,"cost_usd":24.0,"name":"Review","tasks":38,"tokens_per_task":315789}],"projects":[],"tasks":[],"signals":[{"id":"failed:timeout","runs":9,"input_tokens":610000,"output_tokens":61000,"cache_read_tokens":4880000,"cache_creation_tokens":549000,"total_tokens":6100000,"cost_usd":12.2,"share":0.1266,"top_accounts":[{"name":"team-anthropic","tokens":6100000}],"top_tasks":[]},{"id":"after_failure:implement","runs":12,"input_tokens":540000,"output_tokens":54000,"cache_read_tokens":4320000,"cache_creation_tokens":486000,"total_tokens":5400000,"cost_usd":10.8,"name":"Implement","share":0.112,"top_accounts":[],"top_tasks":[]},{"id":"another_round:review","runs":15,"input_tokens":390000,"output_tokens":39000,"cache_read_tokens":3120000,"cache_creation_tokens":351000,"total_tokens":3900000,"cost_usd":7.8,"name":"Review","share":0.0809,"top_accounts":[],"top_tasks":[]}],"counts":[{"id":"check:e2e","name":"e2e","count":11,"passed_on_repeat":7}],"missing_signals":0}'::jsonb || jsonb_build_object('from', d.due - interval '7 days', 'to', d.due,
    'person_wait', jsonb_build_object('seconds', 16200, 'done_tasks', 7, 'unknown_tasks', 1, 'tasks', (
      SELECT jsonb_agg(jsonb_build_object('task_id', t.id, 'task_number', t.number, 'name', left(t.title, 80), 'seconds', w.seconds) ORDER BY w.seconds DESC)
      FROM (VALUES (327, 11400), (321, 3600), (322, 1200)) AS w(n, seconds)
      JOIN tasks t ON t.id = pg_temp.u(w.n)))),
  'Timeouts and repeated runs are the largest part of what did not lead to a result.', 1, d.due, d.due + interval '4 minutes', d.due, d.due + interval '4 minutes'
FROM (SELECT date_trunc('week', now() - interval '6 hours', 'UTC') + interval '6 hours' AS due) d;
INSERT INTO sessions (id, usage_review_id, step_key, step_name, runner_id, account, agent_type, model, ended, created_at)
SELECT pg_temp.u(549), r.id, 'usage_review', 'Usage review', pg_temp.u(401), 'team-anthropic', 'claude', 'sonnet', true, r.created_at FROM usage_reviews r;
INSERT INTO runs (id, session_id, attempt, state, outcome, exit_code, started_at, ended_at, created_at, finished_received_at,
  usage_requests, usage_costed_requests, usage_input_tokens, usage_output_tokens, usage_cache_read_tokens, usage_cache_creation_tokens, usage_cost_micros, usage_models, account, family)
SELECT pg_temp.u(649), pg_temp.u(549), 1, 'succeeded', 'report', 0, r.created_at, r.finished_at, r.created_at, r.finished_at,
  3, 3, 21000, 1800, 9000, 4000, 120000, '{claude-sonnet-5-5}', 'team-anthropic', 'anthropic' FROM usage_reviews r;
UPDATE usage_reviews SET run_id = pg_temp.u(649) WHERE id = pg_temp.u(1501);
INSERT INTO usage_review_findings (id, review_id, number, refs, title, cause, proposal_kind, proposal_title, proposal_text, task_id) VALUES
(pg_temp.u(1511), pg_temp.u(1501), 1, '{failed:timeout}', 'Runs that hit the time limit',
  'Nine runs reached the time limit of their step and started again from the beginning.', 'skill_rule', 'Commit finished work early in long runs',
  'Add a rule to the implementation skill: commit each finished part, so that a repeated run continues from it.', NULL),
(pg_temp.u(1512), pg_temp.u(1501), 2, '{after_failure:implement,check:e2e}', 'Implementation repeated after a flaky check',
  'The check e2e passed on the repeat without a change in seven of eleven failures.', 'check', 'Make the check e2e independent of timing',
  'Find the tests of e2e that wait for a fixed time and let them wait for the event instead.', pg_temp.u(325)),
(pg_temp.u(1513), pg_temp.u(1501), 3, '{another_round:review}', 'Second rounds of the review',
  'Fifteen reviews ran again after a change that only touched documentation.', 'skip_step', 'Skip the second review for documentation only',
  'Let the workflow merge without another review when the change since the last one touches documentation only.', NULL);

-- The history of the work ----------------------------------------------------------------------------------------

-- One open stay for every task that is not done or canceled, and the stays a waiting task had before.
INSERT INTO task_stays (task_id, state, step_key, step_status, audience, reason, started_at)
SELECT id, state, step_key, step_status,
       CASE WHEN state = 'needs_attention' OR step_status = 'waiting_for_person' THEN attention_audience ELSE '' END,
       CASE WHEN step_status <> 'waiting' OR step_status IS NULL THEN ''
            WHEN id = pg_temp.u(342) THEN 'runner_not_ready' ELSE 'no_slot' END, state_changed_at
FROM tasks WHERE state NOT IN ('done', 'canceled');
INSERT INTO task_stays (task_id, state, step_key, step_status, reason, started_at, ended_at) VALUES
(pg_temp.u(306), 'new', NULL, NULL, '', pg_temp.ago(60*2), pg_temp.ago(60)),
(pg_temp.u(306), 'active', 'implement', 'waiting', 'scheduler_paused', pg_temp.ago(60), pg_temp.ago(40)),
(pg_temp.u(306), 'active', 'implement', 'waiting', 'no_slot', pg_temp.ago(40), pg_temp.ago(20));

-- What tasks did and waited for during the last day, before the state they are in now.
INSERT INTO task_stays (task_id, state, step_key, step_status, reason, started_at, ended_at)
SELECT pg_temp.u(h.task), 'active', h.step, h.status, h.reason, pg_temp.ago(h.since), pg_temp.ago(h.until)
FROM (VALUES
(312, 'implement', 'waiting', 'limit_pause', 60*16, 60*12),
(312, 'implement', 'waiting', 'no_slot', 60*12, 60*8),
(312, 'implement', 'running', '', 60*8, 60*4),
(313, 'implement', 'running', '', 60*20, 60*14),
(313, 'review', 'waiting', 'dependency', 60*14, 60*8),
(313, 'ci', 'checking', '', 60*8, 60*6),
(315, 'implement', 'waiting', 'scheduler_paused', 60*10, 60*9),
(315, 'implement', 'running', '', 60*9, 60*8),
(317, 'implement', 'waiting', 'no_slot', 60*22, 60*13),
(317, 'ci', 'checking', '', 60*13, 60*10)
) AS h(task, step, status, reason, since, until);

-- The orchestrator was on for a while: a failure waited with it.
INSERT INTO task_stays (task_id, state, step_key, step_status, audience, started_at, ended_at) VALUES
(pg_temp.u(313), 'needs_attention', 'ci', NULL, 'orchestrator', pg_temp.ago(60*6), pg_temp.ago(60*5));

-- The task the orchestrator passed on waited 25 minutes for a person.
INSERT INTO task_stays (task_id, state, audience, started_at, ended_at) VALUES
(pg_temp.u(321), 'needs_attention', 'person', pg_temp.ago(60*3 + 30), pg_temp.ago(60*3 + 5));

-- The history counts from its oldest row, as if the server had recorded it all along.
UPDATE task_stays SET created_at = (SELECT min(started_at) FROM task_stays);

INSERT INTO runner_slot_changes (runner_id, agent_type, slots, enabled, changed_at)
SELECT c.runner_id, c.agent_type, SUM(c.slots), r.enabled, r.created_at
FROM runner_capacities c JOIN runners r ON r.id = c.runner_id
WHERE c.runner_id <> pg_temp.u(401)
GROUP BY c.runner_id, c.agent_type, r.enabled, r.created_at;

-- One change of slots: the first runner got more of them ten hours ago.
INSERT INTO runner_slot_changes (runner_id, agent_type, slots, enabled, changed_at)
SELECT c.runner_id, c.agent_type, v.slots, r.enabled, v.changed_at
FROM (SELECT runner_id, agent_type, SUM(slots) AS slots FROM runner_capacities GROUP BY runner_id, agent_type) c
JOIN runners r ON r.id = c.runner_id
CROSS JOIN LATERAL (VALUES (LEAST(c.slots, 1), r.created_at), (c.slots, pg_temp.ago(60*10))) AS v(slots, changed_at)
WHERE c.runner_id = pg_temp.u(401);

-- The history of the limits: a week of 15 days for team-anthropic with two resets, one of 8 days for
-- second-openai, which runs out before its reset, and five hour windows that fill up again. Use grows
-- evenly within a window. The newest reading of each is the one above. past_used is what an earlier
-- window used.
INSERT INTO provider_limit_readings (account_id, "window", left_percent, resets_at, first_observed_at, last_observed_at)
SELECT l.account_id, l."window",
       round(100 - CASE WHEN k.n = 0
           THEN (100 - l.left_percent) * extract(epoch FROM t.at - b.start) / extract(epoch FROM l.observed_at - b.start)
           ELSE (h.past_used + (k.n * 17) % h.spread) * extract(epoch FROM t.at - b.start) / extract(epoch FROM h.period)
       END),
       b.start + h.period,
       GREATEST(t.at - h.step, b.start + interval '1 minute'), t.at
FROM (VALUES
('team-anthropic', 'week', interval '7 days', interval '1 hour', 360, 55, 20),
('team-anthropic', 'model:opus', interval '7 days', interval '1 hour', 360, 70, 20),
('second-openai', 'week', interval '7 days', interval '1 hour', 192, 85, 10),
('google-lab', 'five_hour', interval '5 hours', interval '30 minutes', 720, 40, 55),
('second-openai', 'five_hour', interval '5 hours', interval '30 minutes', 384, 30, 45)
) AS h(account, w, period, step, steps, past_used, spread)
JOIN provider_accounts a ON a.name = h.account
JOIN provider_account_limits l ON l.account_id = a.id AND l."window" = h.w
CROSS JOIN LATERAL generate_series(0, h.steps - 1) AS s(n)
CROSS JOIN LATERAL (SELECT l.observed_at - h.step * s.n AS at) AS t
CROSS JOIN LATERAL (SELECT floor(extract(epoch FROM l.resets_at - t.at) / extract(epoch FROM h.period))::int AS n) AS k
CROSS JOIN LATERAL (SELECT l.resets_at - h.period * (k.n + 1) AS start) AS b
-- Nobody read the limits for some hours, which shows as a gap.
WHERE t.at > b.start + interval '1 minute'
  AND t.at NOT BETWEEN l.observed_at - interval '18 hours' AND l.observed_at - interval '9 hours';

-- Every run but the one of an older release records what it took its rules from:
-- a run of a task the workflow of the task, every run the release and a hash.
UPDATE runs SET release = '0.9.0', rules_hash = encode(pg_temp.hash('demo rules'), 'hex')
WHERE skills_repository_url IS NULL AND started_at IS NOT NULL;

UPDATE tasks t SET workflow_revision_id = w.revision_id
FROM projects p, workflows w
WHERE p.id = t.project_id AND w.id = COALESCE(t.workflow_id, p.workflow_id) AND EXISTS (SELECT 1 FROM sessions s JOIN runs r ON r.session_id = s.id WHERE s.task_id = t.id);

UPDATE runs r SET workflow_id = w.id, workflow_revision = v.number
FROM sessions s
JOIN tasks t ON t.id = s.task_id
JOIN projects p ON p.id = t.project_id
JOIN workflows w ON w.id = COALESCE(t.workflow_id, p.workflow_id)
JOIN workflow_revisions v ON v.id = w.revision_id
WHERE r.session_id = s.id AND r.release IS NOT NULL;

-- Statistics: returns with each reason, a check that passed when it ran again, and findings of agents
-- that were canceled with and without a reason.
UPDATE comments SET return_reason = 'finding'
WHERE task_id = pg_temp.u(321) AND kind = 'result' AND step_key = 'review' AND outcome = 'changes_requested';

INSERT INTO comments (task_id, kind, step_key, step_name, outcome, return_reason, body, created_at) VALUES
(pg_temp.u(327), 'result', 'review', 'Review', 'changes_requested', 'conflict', 'Rebase the branch onto the default branch.', pg_temp.ago(60*24*2 + 300)),
(pg_temp.u(327), 'result', 'review', 'Review', 'approved', NULL, 'Approved after the rebase.', pg_temp.ago(60*24*2 + 240)),
(pg_temp.u(329), 'result', 'review', 'Review', 'changes_requested', NULL, 'One link still points to the old page.', pg_temp.ago(60*24*6 + 300)),
(pg_temp.u(329), 'result', 'ci', 'Wait for CI', 'failed', NULL, 'Checks failed: lint.', pg_temp.ago(60*24*6 + 200));

INSERT INTO checks (id, task_id, runner_id, step_key, action, state, timeout_seconds, outcome, detail, finished_at, created_at, sent_at) VALUES
(pg_temp.u(910), pg_temp.u(329), pg_temp.u(401), 'ci', 'wait_for_ci', 'finished', 3600, 'failed', 'Checks failed: lint.', pg_temp.ago(60*24*6 + 200), pg_temp.ago(60*24*6 + 230), pg_temp.ago(60*24*6 + 230)),
(pg_temp.u(911), pg_temp.u(329), pg_temp.u(401), 'ci', 'wait_for_ci', 'finished', 3600, 'ok', 'Failed first and passed on the repeat: e2e', pg_temp.ago(60*24*6 + 100), pg_temp.ago(60*24*6 + 160), pg_temp.ago(60*24*6 + 160));

UPDATE tasks SET cancel_reason = 'not_wanted' WHERE id = pg_temp.u(323);
INSERT INTO tasks (id, project_id, title, description, priority, state, entry_step_key, created_by, cancel_reason, state_changed_at, created_at, updated_at) VALUES
(pg_temp.u(345), pg_temp.u(201), 'Name the generated files in the review skill again', 'Another task covers it.', 'low', 'canceled', 'triage', 'agent', 'duplicate', pg_temp.ago(60*24*4), pg_temp.ago(60*24*4 + 30), pg_temp.ago(60*24*4)),
(pg_temp.u(344), pg_temp.u(201), 'Log every request body', 'Canceled without a reason.', 'low', 'canceled', 'triage', 'agent', NULL, pg_temp.ago(60*24*3), pg_temp.ago(60*24*3 + 30), pg_temp.ago(60*24*3));

-- The handover record: a finished and an active task whose branch a run pushed.
UPDATE tasks SET branch_pushed = true, lease = 1, pushed_commit = encode(substring(pg_temp.hash('demo commit ' || number) FROM 1 FOR 20), 'hex')
WHERE id IN (pg_temp.u(310), pg_temp.u(321));

-- The cost of each run by kind of token, by the relative list prices: input 100, output 500, cache read 5,
-- cache write 200. Input takes the rest, so the parts add up to the cost. A run that wrote much to the cache
-- and read nothing saved less than nothing. Run 608 has no split, as a run from before the split.
UPDATE runs r SET usage_split_requests = r.usage_costed_requests,
  usage_output_cost_micros = w.output,
  usage_cache_read_cost_micros = w.cache_read,
  usage_cache_write_cost_micros = w.cache_write,
  usage_input_cost_micros = r.usage_cost_micros - w.output - w.cache_read - w.cache_write,
  usage_cache_saved_micros = w.all_as_input - r.usage_cost_micros
FROM (
  SELECT id,
    floor(usage_cost_micros::numeric * usage_output_tokens * 500 / total)::bigint AS output,
    floor(usage_cost_micros::numeric * usage_cache_read_tokens * 5 / total)::bigint AS cache_read,
    floor(usage_cost_micros::numeric * usage_cache_creation_tokens * 200 / total)::bigint AS cache_write,
    floor(usage_cost_micros::numeric * ((usage_input_tokens + usage_cache_read_tokens + usage_cache_creation_tokens) * 100
      + usage_output_tokens * 500) / total)::bigint AS all_as_input
  FROM (
    SELECT id, usage_cost_micros, usage_input_tokens, usage_output_tokens, usage_cache_read_tokens,
      usage_cache_creation_tokens, usage_input_tokens * 100 + usage_output_tokens * 500
        + usage_cache_read_tokens * 5 + usage_cache_creation_tokens * 200 AS total
    FROM runs
    WHERE usage_cost_micros > 0 AND id <> pg_temp.u(608)
  ) AS priced
  WHERE total > 0
) AS w
WHERE r.id = w.id;

-- A computer that reports the usage of its sessions outside windkraft: two models over several days, one
-- of them without a price.
INSERT INTO usage_reporters (id, user_id, name, account, token_hash, last_report_at, created_at, updated_at) VALUES
(pg_temp.u(1701), pg_temp.u(101), 'Laptop of Anna', 'team-anthropic', pg_temp.hash('demo usage token 1'), pg_temp.ago(35), pg_temp.ago(60*24*12), pg_temp.ago(35));

INSERT INTO external_requests (reporter_id, request_hash, session_hash, model, input_tokens, output_tokens,
  cache_read_tokens, cache_creation_tokens, cost_micros, input_cost_micros, output_cost_micros,
  cache_read_cost_micros, cache_write_cost_micros, cache_saved_micros, occurred_at)
SELECT pg_temp.u(1701), pg_temp.hash('demo external request ' || n), pg_temp.hash('demo external session ' || day),
  CASE WHEN priced THEN 'claude-sonnet-5-5' ELSE 'claude-preview' END,
  1500 + n * 40, 900 + n * 25, 40000 + n * 900, 2500 + n * 60,
  CASE WHEN priced THEN (1500 + n * 40) * 3 + (900 + n * 25) * 15 + (40000 + n * 900) * 3 / 10 + (2500 + n * 60) * 15 / 4 END,
  CASE WHEN priced THEN (1500 + n * 40) * 3 END,
  CASE WHEN priced THEN (900 + n * 25) * 15 END,
  CASE WHEN priced THEN (40000 + n * 900) * 3 / 10 END,
  CASE WHEN priced THEN (2500 + n * 60) * 15 / 4 END,
  CASE WHEN priced THEN (40000 + n * 900) * 27 / 10 - (2500 + n * 60) * 3 / 4 END,
  pg_temp.ago(35 + day * 60*24 + n % 6 * 7)
FROM (SELECT n, n / 6 AS day, n % 6 < 4 AS priced FROM generate_series(0, 41) AS n) AS r;
