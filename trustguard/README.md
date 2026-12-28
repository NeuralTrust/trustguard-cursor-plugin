# NeuralTrust for Cursor

[NeuralTrust](https://neuraltrust.ai) in one Cursor plugin:

1. **TrustGuard** — AI firewall on agent hooks (prompts, tool calls, tool results).
2. **TrustGate MCP Gateway** — remote MCP tools through your org’s MCP plane.

| Surface | When it runs | Backend |
|---|---|---|
| Hooks (`beforeSubmitPrompt`, `preToolUse`, `beforeMCPExecution`, `beforeReadFile`, `postToolUse`, `postToolUseFailure`) | Every agent turn / tool | TrustGuard `POST /v1/evaluate` |
| MCP server **TrustGate** | When the agent uses MCP tools | TrustGate MCP plane `…/{consumer}/mcp` |

An admin creates **one Cursor collector** (firewall) and **one MCP consumer**
(tools). IT deploys firewall credentials by MDM and MCP connection values as
plugin variables (or OAuth). Developers do not need a NeuralTrust account for
the firewall path.

## Enterprise rollout

### 1. TrustGuard firewall (hooks)

1. In NeuralTrust, create a **Cursor** collector and mint a collector API key (`tgk_…`).
2. Deploy this plugin (Team Marketplace, marketplace, or image).
3. Push managed config with MDM:

```json
{
  "data_url": "https://trustguard.example.com",
  "api_key": "tgk_ORG_CURSOR_COLLECTOR",
  "fail_mode": "closed"
}
```

| OS | Managed config path |
|---|---|
| macOS | `/Library/Application Support/TrustGuard/cursor.json` |
| Linux | `/etc/trustguard/cursor.json` |
| Windows | `%ProgramData%\TrustGuard\cursor.json` |

Attribution sends the Cursor account email as `attributes.user.email`. The
collector already identifies the source. `consumer_id` is only sent when set
via `TRUSTGUARD_CONSUMER_ID` or `consumer_id` in config.
If a local headless hook omits the email, the [desktop fallback](#headless-email-fallback)
is on by default.

`attributes.cursor` carries the event's own fields, without its content or the
MCP server address. For `beforeMCPExecution` it carries only the event
name, the tool, the server name, the model and the ids. The plugin adds two:

| Attribute | Value |
|---|---|
| `plugin_version` | Version of the `trustguard-cursor` binary |
| `ci` | `"true"` when the `CI` environment variable is true; omitted otherwise |

`attributes.model` names the model for a Control's **Model** scope. `name` is
Cursor's `model_id`, or `model` when there is none. `provider` is `anthropic`,
`openai`, `google` or `xai` when the name is one of theirs. Cursor does not
report the provider, so any other name is sent without one.

### 2. TrustGate MCP Gateway (tools)

1. In NeuralTrust, create/select an **MCP consumer** and open **Connect**.
2. Copy the MCP URL (`https://{host}/{consumer-slug}/mcp`).
3. Set plugin variables (team admin once, or each developer under
   **Customize → Plugins → NeuralTrust → Configure**):

| Variable | Required | Notes |
|---|---|---|
| `TRUSTGATE_MCP_URL` | Yes | Full URL from Connect |
| `TRUSTGATE_MCP_API_KEY` | If API-key auth | Header `X-AG-API-Key`. Leave empty for **OAuth** |
| `TRUSTGATE_GATEWAY_SLUG` | Hybrid only | Header `X-AG-Gateway-Slug` |

OAuth consumers only need the URL — Cursor opens the login flow on first use.

**Do not** put the TrustGuard `tgk_…` key in MCP variables. Different product,
different credential.

## What the firewall evaluates

| Cursor event | When it runs | What TrustGuard sees |
|---|---|---|
| `beforeSubmitPrompt` | User hits send | The prompt (`llm` / input) |
| `preToolUse` | Before a built-in tool runs | Shell command (`all`) or tool call (`mcp` / input) |
| `beforeMCPExecution` | Before an MCP tool runs | Tool call and available server identity (`mcp` / input) |
| `beforeReadFile` | Before the model gets the text of a file | The text it is about to read (`mcp` / output) |
| `postToolUse` | After a tool returns | Tool output (`mcp` / output) |
| `postToolUseFailure` | After a tool fails, such as a command with a non-zero exit code | Error text, marked `isError` (`mcp` / output) |

A failed call is sent only when it is the tool's own result: not when a hook
denied the call, the person rejected it or stopped it. Cursor gives other
refusals the same shape as an error, so one with a variable text is sent, such as
the person's own words or an admin rule. An MCP tool that answers with an error
arrives in `postToolUse` and keeps its `isError`; an error Cursor writes for the
call, such as a lost connection, is marked the same way. So is a rejected MCP call
that Cursor reports as an error, which TrustGuard does not count as a failure.

The packaged plugin supplies both tool registrations. For custom registrations,
use `trustguard-cursor hook --paired-mcp` for `preToolUse` when `beforeMCPExecution`
runs `trustguard-cursor hook`. A standalone `preToolUse` uses `trustguard-cursor hook`
for all tools. The MCP event inherits the `preToolUse` event preference unless
`events.beforeMCPExecution` is configured explicitly. With only `preToolUse`
enabled, it evaluates all tool calls.

Cursor reports the server name and endpoint for remote MCP tools. When the
reported URL exactly matches the named server in the user or workspace
`.cursor/mcp.json`, the plugin sends it to TrustGuard as configured. Other
reports use the available identifying URL components or the server name alone.

Cursor supplies the current MCP destination in `beforeMCPExecution`. The plugin
forwards the original arguments and hook-local call ID to Guard there. The paired
`preToolUse` event names only the tool, so the plugin leaves its arguments alone,
including when a gateway previously exposed a tool with the same name. On the
tested Cursor CLI, TrustGate receives no shared ID. If its request policy also
runs the same Rate Limit Control, both checks can count.

### Verdicts

| TrustGuard status | Prompt (`beforeSubmitPrompt`) | Tool call (`preToolUse` or `beforeMCPExecution`) | File text (`beforeReadFile`) | MCP result (`postToolUse`) | Other tool result (`postToolUse`, `postToolUseFailure`) |
|---|---|---|---|---|---|
| `block` | Dropped, with the reason | Denied, with the reason | Read denied, with the reason | Replaced with a notice that gives the reason | Context injected: `TrustGuard blocked this tool result: <reason>`, the call was already made, and treat result as untrusted |
| `ask` | Submitted with the reason as a warning (no confirmation UI) | `permission: "ask"`, with the reason | Allowed | Allowed | Allowed — must not revoke an already-approved tool |
| `transform` (a mask) | Dropped | Denied | Read denied | Replaced with the masked result | Context injected: treat result as untrusted |
| `report` | Allowed, optional notice for the person | Allowed, optional notice for the person | Allowed, optional notice for the person | No-op | No-op |
| `allow` / `skip` | Allowed | Allowed | Allowed | No-op | No-op |

Notes:

- The reason is the text TrustGuard gives for the verdict: `evidence.public_reason` of
  the first finding that has one and whose action is the response status,
  skipping controls that did not run (`not_executed`). It is kept to one
  printable line of at most 1 KiB. `block` says
  `TrustGuard blocked this action: <reason>` and `ask` says
  `TrustGuard needs your approval: <reason>`. Without a reason they say
  `TrustGuard blocked this action` and
  `A TrustGuard policy needs your approval to continue.` The person and the model see it on a
  denied tool call, only the person on a dropped prompt, and only the model on a
  tool result. A TrustGuard that does not send that field yet gets the texts
  without a reason.
- `report` (Monitor) tells the model nothing. The notice goes in `user_message`,
  which is for the person; Cursor CLI 2026.12.15 does not show it on an allowed
  call. `"report_notice": false` turns it off.
- Cursor has no confirmation UI for prompts. A gate `ask` on
  `beforeSubmitPrompt` still submits, with a warning.
- A `transform` verdict (a mask) is always denied for prompts and tool calls:
  the plugin does not rewrite input, and the original is never forwarded.
  Cursor cannot mask a file's text either, so the read is denied.
- Cursor lets `postToolUse` replace the result of an MCP tool only. A masked
  result over `max_content_bytes` is replaced with the notice.
  `structuredContent` is dropped from a masked result when it comes back unchanged.
  Any other tool's result still reaches the model, flagged as untrusted.
- `transform_action` is accepted in config and ignored.
- `postToolUse` cannot revoke a tool that already ran. Detector findings
  become `additional_context`. A gate `ask` on output is ignored so an
  approved PreToolUse is not re-challenged.

### Managed mode (firewall)

When the managed file ships an `api_key` or a `broker` setting, the install
is **managed**:

- Locked: `api_key`, `data_url`, `fail_mode`, `broker`, `broker_endpoint`, `headless_email_fallback` —
  user file and env cannot replace them. A developer cannot disable or
  redirect the org firewall.
- Soft prefs still layer: `timeout_ms`, `transform_action`, `events`,
  `consumer_id`.

### Headless email fallback

Some local Grok Build hooks report `cursor_version: "headless"` with an
empty or missing `user_email`. By default, the plugin checks the local
agent and reads the cached Cursor account email for these hooks. IT can
use the same configuration on every machine. No email goes in the file.

**To opt out**, add `"headless_email_fallback": false` to your existing
`~/.trustguard/cursor.json`. On managed installs, IT must set it in the
[system file](#1-trustguard-firewall-hooks). This disables only the cache
lookup. Cursor's own hook email always takes precedence.

The cache reflects the default desktop profile and may be stale. It cannot
confirm who started a specific chat. Consider opting out for shared OS
logins, multiple active Cursor accounts or custom profiles, especially
when team policies depend on email.

The plugin checks that the hook descends from the same user's local agent
and recognizes the bundled runtime in these locations.

| OS | Supported installs | Local agent check |
|---|---|---|
| macOS | Cursor or Grok Build in `/Applications` | `grok-agents` listening on the default user socket |
| Windows | Cursor or Grok Build under `%LOCALAPPDATA%\Programs` or `%ProgramFiles%` | Process ID and creation time checked against the default agent record |
| Linux | `/usr/share/cursor`, `/usr/share/grok-build`, `/opt/Cursor` or `/opt/cursor` | Process ID, boot ID and start time checked against the default agent record |

Only direct collector calls use this lookup. The plugin queries just
`cursorAuth/cachedEmail` in the default profile's `state.vscdb` in read-only
mode. It uses system SQLite on macOS and the agent's bundled Node SQLite
support on Windows and Linux. It skips CI, SSH, WSL, detected remote
contexts and elevated hooks. An unrecognized installation, failed check,
unavailable cache, invalid address or conflict with `CURSOR_USER_EMAIL`
leaves the event without a fallback email. TrustSensor evaluations keep
their existing identity handling.

On success, the plugin sends `attributes.user.email` and sets
`attributes.source.email_source` to `desktop_cache`. The original hook
metadata and `consumer_id` stay unchanged. To verify, send a harmless
prompt in the affected mode and check **User** and **Application** in Activity.

## Local / BYO setup

### Firewall

1. Install the plugin (marketplace, local repo, or `make install-local`).
2. Write `~/.trustguard/cursor.json` (`chmod 600`):

```json
{
  "data_url": "https://trustguard.example.com",
  "api_key": "tgk_REPLACE_ME",
  "fail_mode": "closed"
}
```

3. Smoke-test:

```bash
echo '{"hook_event_name":"preToolUse","tool_name":"Shell","tool_input":{"command":"echo hello"},"user_email":"you@company.com"}' \
  | trustguard-cursor hook
# → {"permission":"allow"}
```

The first hook event downloads the pinned `trustguard-cursor` binary into
`~/.trustguard/bin` in the background (SHA-256 verified). Until it lands, the
bootstrap answers per `fail_mode`, resolved as the binary does: with
`fail_mode: closed` it denies the event (`beforeSubmitPrompt`, `preToolUse`,
`beforeMCPExecution`, `beforeReadFile`; `postToolUse` cannot block, so its result is marked
untrusted), otherwise it allows so the editor never bricks. It answers the same way when the
binary exits with an error. A binary already on `PATH` always
wins (manual / MDM installs).

### MCP Gateway

1. Set **TrustGate MCP URL** (and API key if not OAuth) in plugin Configure.
2. Reload the window; confirm **TrustGate** under MCP servers in Customize.
3. Ask the agent to use a tool from a toolkit bound to that consumer.

The plugin skill `setup-trustguard` walks through firewall + MCP setup inside Cursor.

## Configuration reference

### Firewall (hooks)

Layer order: managed file → user file → environment.

| Env | File key | Default | Notes |
|---|---|---|---|
| `TRUSTGUARD_DATA_URL` | `data_url` | `http://localhost:8081` | Locked when managed |
| `TRUSTGUARD_API_KEY` | `api_key` | — | Org Cursor collector key (`tgk_…`). Locked when managed |
| `TRUSTGUARD_FAIL_MODE` | `fail_mode` | `open` | `closed` recommended in enterprise. Locked when managed |
| `TRUSTGUARD_BROKER` | `broker` | `auto` | `auto` evaluates through the TrustSensor broker where it serves the hook; `off` always uses `api_key`. Locked when managed |
| `TRUSTGUARD_BROKER_ENDPOINT` | `broker_endpoint` | the agent's socket or pipe | For tests. Locked when managed |
| `TRUSTGUARD_TRANSFORM_ACTION` | `transform_action` | _(ignored)_ | Accepted so existing config files load; a mask is denied whatever the value |
| `TRUSTGUARD_TIMEOUT_MS` | `timeout_ms` | `5000` | Per `/v1/evaluate` call |
| `TRUSTGUARD_CONSUMER_ID` | `consumer_id` | _(unset)_ | Only source of `consumer_id`; omitted when unset. Cursor `user_email` goes to `attributes.user.email` |
| — | `headless_email_fallback` | `true` | [Use the local Cursor account cache for eligible headless hooks](#headless-email-fallback). Locked when managed. |
| — | `max_content_bytes` | `262144` | Clip size for file text, tool output and errors sent to the guard |
| — | `report_notice` | `true` | Surface report-only findings to the user |
| — | `events` | all on | e.g. `{"postToolUse": false}`. `beforeReadFile` and `postToolUseFailure` follow `postToolUse` unless set |

Path overrides: `TRUSTGUARD_CURSOR_SYSTEM_CONFIG`, `TRUSTGUARD_CURSOR_CONFIG`.

No API key and no TrustSensor broker → stderr warning and **allow
everything** (fail open).

### TrustSensor broker (devices with the endpoint agent)

Where the TrustSensor endpoint agent runs, the hook evaluates through its
local broker (`/var/run/trustsensor/broker.sock` on macOS,
`/run/trustsensor/broker.sock` on Linux, `\\.\pipe\TrustSensor.Broker` on
Windows) before anything else. The agent authenticates the device to
TrustGuard with a token TrustLens issues, and states who ran the hook (the
MDM email of the OS account), so the device needs no `tgk_…` key. The broker
evaluates for the team's Cursor hook integration.

| The broker | The hook |
|---|---|
| Serves the hook | Uses TrustGuard's answer; a TrustGuard error applies `fail_mode` |
| Is absent, or answers `not_configured` | Evaluates with `api_key` as before; without one, allows |
| Answers `unavailable` | Applies `fail_mode` (it does not fall back to the key) |

The hook uses the socket only if root owns it and its directory; on Windows,
only a pipe the system owns. Agent side: TrustSensor `docs/broker.md`.

### MCP Gateway (plugin variables)

Set in Cursor **Plugins → Configure** (not in `cursor.json`):

| Variable | Header / field | Notes |
|---|---|---|
| `TRUSTGATE_MCP_URL` | MCP `url` | Required |
| `TRUSTGATE_MCP_API_KEY` | `X-AG-API-Key` | Optional; empty for OAuth |
| `TRUSTGATE_GATEWAY_SLUG` | `X-AG-Gateway-Slug` | Optional; hybrid |

## Plugin layout

```
trustguard/
├── .cursor-plugin/plugin.json   # manifest, variables, mcpServers
├── mcp.json                     # TrustGate remote MCP entry (${…} placeholders)
├── assets/logo.svg
├── hooks/
│   ├── hooks.json               # beforeSubmitPrompt, preToolUse, beforeMCPExecution, beforeReadFile, postToolUse, postToolUseFailure
│   ├── trustguard-hook.cmd      # entry on every OS
│   ├── trustguard-hook.sh       # macOS / Linux bootstrap
│   └── trustguard-hook.ps1      # Windows bootstrap
└── skills/setup-trustguard/     # guided setup (firewall + MCP)
```

Every hook runs one file, `./hooks/trustguard-hook.cmd`, so one `hooks.json`
works on every OS. A POSIX shell runs its first line, which starts
`trustguard-hook.sh`. Windows runs the rest, which starts `trustguard-hook.ps1`
and passes `--paired-mcp` on as `-PairedMCP`.

Keep it a single command. Some Cursor runners append the event as a heredoc.
With `a || b`, that input goes only to `b`. Other runners pipe the event to the
command. Windows PowerShell 5.1 cannot parse `||`.

On macOS and Linux, preserve the executable bit on `trustguard-hook.cmd`
when copying the plugin so the shell can start the hook.

## Developing this repo

```bash
make build          # ./bin/trustguard-cursor
make test
make install-local  # copy into ~/.cursor/plugins/local/trustguard
                    # (Cursor rejects symlinks that point outside that tree)
```

Branch from `main` and target `main` with your pull request. The Dev workflow
replaces `dev` with each verified pilot build. Stable releases ship through
a separate `release/vX.Y.Z` pull request. See the
[branching and release guide](https://github.com/NeuralTrust/trustguard-cursor-plugin#branching-strategy)
for build verification and rollback.
