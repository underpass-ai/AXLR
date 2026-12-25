# Configuration reference

The interactive console, `axlr-tui`, reads its configuration from a few JSON files in one private directory. This page describes each file, every key it accepts, its default, its limits, what refuses it and what writes it. The [console guide](console.md) explains the behaviour behind most keys in context; this page is the exhaustive list. The JSON worker (`axlr`) and the HTTP service read none of these files: see the [worker contract](worker.md) and the [service configuration](api.md).

Everything below was read from the code on 13 October 2026. The source of truth is [user_settings.go](../tui/adapters/storage/user_settings.go) and its siblings for `settings.json`, [mcp_config.go](../tui/adapters/storage/mcp_config.go) for `mcp.json`, [manifest.go](../plugins/manifest.go) for MCP manifests and [credentials.go](../tui/adapters/storage/credentials.go) for `credentials.json`.

## Where the files live

Each base directory is the XDG variable when it holds an **absolute** path; a relative or empty value is ignored and the fallback under `$HOME` applies. Without an absolute `HOME` either, the launch stops (`absolute HOME or XDG_CONFIG_HOME is required for settings`, and the same for the state and data bases). On Windows supply an absolute `HOME`, or the XDG variables, as [getting started](getting-started.md) says.

| Base | Variable | Fallback | AXLR directory (`<config>`, `<state>`, `<data>` below) |
|:--|:--|:--|:--|
| Configuration | `XDG_CONFIG_HOME` | `$HOME/.config` | `<base>/axlr` |
| State | `XDG_STATE_HOME` | `$HOME/.local/state` | `<base>/axlr` |
| Data | `XDG_DATA_HOME` | `$HOME/.local/share` | `<base>/axlr` |
| Runtime | `XDG_RUNTIME_DIR` | `<state>` | `<base>/axlr/engines` (sockets of [shared engines](console.md#shared-engines) only) |

Files in `<config>`:

| File | Holds | Written by |
|:--|:--|:--|
| [`settings.json`](#settingsjson) | Every user setting: model, language, appearance, approvals, local models, budgets, ceremonies, sandbox, Jev, diagnostics | You, and the console for the keys listed in [who writes settings.json](#who-writes-settingsjson) |
| `settings.json.lock` | Empty lock file that serializes writers of `settings.json` | The console (`0600`) |
| [`credentials.json`](#credentialsjson) | The OpenRouter key and the TypeSafe (Jev) key the setup assistant saved; `OPENROUTER_API_KEY` and `TYPESAFE_API_KEY` win when set | The setup assistant |
| [`mcp.json`](#mcpjson) | MCP server registrations and their approval policy | You, `/mcp`, `/plugin`, `/update`, `P` on MADE |
| `mcp.json.lock` | Lock file that serializes writers of `mcp.json` | The console (`0600`) |
| [`approvals.json`](#approvalsjson-legacy) | Legacy approval choices, read until `settings.json` has an `approvals` section | Older consoles only |
| `engines/<id>-<random>.json` | [MCP manifests](#mcp-manifests) for the KMP and MADE engines AXLR installed | `/update`, the setup assistant |
| `plugins/<id>.json` | MCP manifests for Streamable HTTP servers added by URL in `/mcp` | `/mcp` |

`approvals.json` is looked up beside the MCP configuration in use, so `--mcp-config /other/dir/mcp.json` reads `/other/dir/approvals.json`. `engines/` and `plugins/` are created beside the MCP configuration as well. `settings.json` and `credentials.json` always come from `<config>`: `--mcp-config` selects connections, not another settings file.

### Profiles

A profile is a configuration of its own: its own `settings.json` and `mcp.json`, so that changing one never breaks another. Give each group of bots, each project or a second way of working its own. Name it with `AXLR_PROFILE=<name>` or `--profile <name>` (the flag wins); every command reads it, `axlr-tui setup` and `axlr-tui skills` included.

| | Without a profile | With `--profile qa` |
|:--|:--|:--|
| `settings.json`, `mcp.json`, `engines/`, `plugins/` | `<config>/` | `<config>/profiles/qa/` |
| `credentials.json` | `<config>/` | `<config>/` (shared) |
| State and data | `<state>`, `<data>` | the same |

A name is lower-case letters, digits, `-` and `_`, at most 63 characters. The directory must exist: a misspelt name stops the launch (`profile qa does not exist: create …`) rather than starting from an empty configuration. To start a profile from the default one, copy it:

```bash
mkdir -p ~/.config/axlr/profiles/qa && cp ~/.config/axlr/settings.json ~/.config/axlr/profiles/qa/
```

Nothing is merged: a profile does not see the default `settings.json`. The launch prints `axlr-tui: profile: <name>` beside the settings path.

Files in `<state>` and `<data>` are AXLR's own records, not configuration, but they are part of the picture:

| Path | Contents |
|:--|:--|
| `<state>/sessions/` | Saved sessions, their usage ledgers (`<id>.usage.json`), the tool definitions they offered (`tools/<sha256>.json`, one file per distinct tool set, named by the session file since 14 October 2026; a deleted session's set goes once no session names it, after an hour) and side files, among them `<id>.instance`, the session's MADE instance with the live claim's fence, the last turn's record, the KMP entries still to write (see [the session ceremony](ceremonies.md#the-session-ceremony)), the session's KMP agent and context and the prompt its memory was last recalled for (see [what the model sees](runbooks/kmp.md#what-the-model-sees)) |
| `<state>/install-id` | This install's id, drawn once: the console reports to MADE with it as its incarnation |
| `<state>/made-grant` | The id of the MADE work grant this console last issued (or found it could not issue: a remote or operator-managed engine), so a changed grant is issued once |
| `<state>/logs/` | Diagnostics traces (`trace-<pid>-<n>.jsonl`), payload captures (`*.jsonl.payloads-<n>/`) and the app log `axlr.log`; see [diagnostics and privacy](console.md#diagnostics-and-privacy) |
| `<state>/session-labels.json` | Session titles, abouts and archive marks |
| `<state>/bytes-per-token.json` | Measured bytes per prompt token per remote model, shared by every console |
| `<state>/model-stats.json` | Each model's last requests (tokens, cost, latency, failures), by provider, shared by every console and service of the install: what an [execution's routing](runtime-contract.md#routing-per-execution) ranks its candidates by. At most 32 requests per model and provider, 8 providers, 64 models; requests older than seven days are not counted. Deleting it forgets what the models did |
| `<state>/plans.json`, `<state>/repairs.json` | The plan and the repair/improvement registries |
| `<state>/runs/` | One lock per running console, so registries can tell a stopped console from a live one |
| `<state>/forged-tools/` | The registry of [forged tools](console.md#forged-tools), one per workspace |
| `<state>/model-preference.json`, `<state>/ui-preference.json` | Legacy preferences, read only while `settings.json` does not exist |
| `<data>/plugins/` | Packages installed with `/plugin` |
| `<data>/repairs/` | Default clone directory of `/repair` and `/improve` (`repair.directory` overrides it) |
| `<data>/engines/` | KMP and MADE packages downloaded by `/update` or the setup assistant |
| `<git top level>/.kernel`, `$XDG_DATA_HOME/kmp/default` | The KMP store the console opens for a workspace: the checkout's own inside a git repository, the per-user default outside one, unless the `kmp` entry's `env` pins another directory (KMP's own data; see the [KMP runbook](runbooks/kmp.md#let-axlr-install-it)) |
| `$HOME/.local/state/underpass-made/`, `$HOME/.config/underpass-made/embedded/` | MADE's default embedded store and its private configuration, created by the package's setup (MADE's own files). The launcher receives only `HOME` and `PATH`, so these paths ignore the XDG variables |

## settings.json

Path: `<config>/settings.json`, that is `$XDG_CONFIG_HOME/axlr/settings.json`, else `$HOME/.config/axlr/settings.json`. The launch prints it (`axlr-tui: settings: <path>`). There is no flag to choose another one.

### File requirements

The console opens the file without following a symbolic link and checks the open descriptor, so a path swapped for a link is refused rather than followed. When the file is read:

- A missing file is not an error: the console uses the defaults, or the [legacy preferences](#legacy-preference-files).
- It must be a regular file, not writable by group or others, and at most 64 KiB (65,536 bytes). Mode `0644` is accepted for reading; `0664` or `0666` is not. Otherwise: `settings.json must be a regular, non-writable-by-others file of at most 64 KiB`. On Windows the permission bits are not checked; the ACLs govern access.
- Its bytes must be valid UTF-8 (`invalid settings.json size or UTF-8`).
- It must hold exactly one JSON object. `null`, a JSON value of the wrong type for a key, or a second value after the first (`{"theme":"ink"} {"theme":"paper"}`) give `invalid settings.json JSON`.
- The object must then pass validation; each refusal names the key, as listed per key below.

Any of these stops the launch before the terminal opens. The console never rewrites a file it cannot read: every save reads the current file first and fails if it is invalid, so the file stays exactly as you left it.

A save (from `/model`, `/theme`, `/autonomy`, an always-allow choice or the setup assistant):

1. creates `<config>` with mode `0700` if needed;
2. opens `settings.json.lock` (created `0600`), which must itself be a private regular file, otherwise `settings lock <path> has mode … and must not be readable or writable by other accounts; run chmod 600 <path>`, and takes an exclusive lock on it, waiting while another console holds it;
3. reads the current file, applies the one change, validates the result;
4. writes it with two-space indentation and a final newline to a temporary `.axlr-settings-*` file of mode `0600` in the same directory, syncs it, renames it over `settings.json` and syncs the directory.

Two consoles saving different keys at the same moment keep both changes. A result over 64 KiB is refused (`settings.json exceeds 64 KiB`).

Edits you make by hand take effect on the next launch. The exception is `favorite_models`, which `/model` reads again each time it opens.

### Key names and unknown keys

- **Top level.** Key names match case-insensitively when read (`"PROMPT_TOKENS"` sets `prompt_tokens`) and are written back in lower case, once. A key this version does not know is kept, with its value untouched, and written back on every save, so a setting added by a newer AXLR survives an older console saving the theme.
- **Inside `approvals`.** The same: unknown keys are kept.
- **Inside `models`.** Every key is checked, case-sensitively: an unknown key (`"providr"`, or `"Provider"`) stops the launch. See [models](#models-per-model-openrouter-options).
- **Inside every other section** (`repair`, `jev`, `plan`, `jobs`, `engines`, `exec_sandbox`, `ceremonies`, each `local_models` entry). Field names match case-insensitively, and an unknown or misspelt field is **ignored without a message and dropped on the next save**. `"repair": {"repositry": "me/fork"}` repairs `underpass-ai/AXLR`. Check spelling against this page.

A `null` value for a whole section means the section is absent. Every key is optional.

### Who writes settings.json

| Action | Keys written |
|:--|:--|
| `/model`: Ctrl+Enter (or Ctrl+D) on a model, or the first model chosen while no default is saved | `model` |
| `/model`: Ctrl+S on a model | `favorite_models` |
| `/theme`: Enter | `theme`, `icons`, `reduce_motion` |
| `/natural-writing` | `natural_writing` |
| `/autonomy on`, `/autonomy off`, `F` on an approval card | `approvals.autonomous` |
| `L` on an approval card | `approvals.allowed` |
| The setup assistant (`axlr-tui setup`, or the first launch in a terminal) | `language`, `model`, `local_models` |

Nothing else writes the file; every other key is yours to edit. Each save rewrites the whole file from its parsed form: your formatting and key order are not kept, keys are written in alphabetical order, and `model`, `language`, `theme`, `icons` and `reduce_motion` are always written, with their defaults when you left them out.

### Legacy preference files

Older consoles kept the model in `<state>/model-preference.json` and the theme, icons and motion in `<state>/ui-preference.json`. While `settings.json` does not exist, the console reads those two files and starts from their values; an invalid one is ignored with a line on stderr (`ignoring invalid saved UI preference`, `ignoring invalid saved model preference`). The first save creates `settings.json` with them, and the old files are left in place and never read again. `approvals.json` follows the same pattern; see [approvals.json (legacy)](#approvalsjson-legacy).

### Model identifiers

Wherever a key takes a model id (`model`, `reviewer_model`, `favorite_models`, `plan.model`, the keys of `models`, `local_models[].id` and `local_models[].model`), the value must be valid UTF-8, contain no control characters and not be empty or only spaces. The console does not check that the model exists: OpenRouter refuses an unknown id at the first request.

### Keys at a glance

| Key | Type | Default | Section |
|:--|:--|:--|:--|
| `model` | string | `""` (choose in `/model`) | [Model and appearance](#model) |
| `favorite_models` | array of strings | `[]` | [favorite_models](#favorite_models) |
| `reviewer_model` | string | `""` (the session's model) | [reviewer_model](#reviewer_model) |
| `language` | `"en"` \| `"es"` | `"en"` | [language](#language) |
| `theme` | string | `"auto"` | [theme](#theme) |
| `icons` | string | `"safe"` | [icons](#icons) |
| `reduce_motion` | boolean | `false` | [reduce_motion](#reduce_motion) |
| `natural_writing` | boolean | `false` | [natural_writing](#natural_writing) |
| `notify` | `"bell"` \| `"osc"` \| `"off"` | `"bell"` | [notify](#notify) |
| `approvals` | object | absent (manual approval); a clean install writes `autonomous: true` with `always_ask` | [approvals](#approvals) |
| `context_tokens` | integer | `0` (no cap) | [context_tokens](#context_tokens) |
| `prompt_tokens` | integer | `0` (75,000); a clean install writes it | [prompt_tokens](#prompt_tokens) |
| `turn_tool_calls` | integer | `0` (32) | [turn_tool_calls](#turn_tool_calls) |
| `tool_failure_streak` | integer | `0` (3) | [tool_failure_streak](#tool_failure_streak) |
| `max_session_usd` | number | `0` (no limit) | [max_session_usd](#max_session_usd) |
| `local_models` | array of objects | `[]` | [local_models](#local_models) |
| `routing` | object | absent (each execution asks its session's model) | [routing](#routing) |
| `models` | object | `{}` | [models](#models-per-model-openrouter-options) |
| `exec_sandbox` | object | absent (`mode: off`) | [exec_sandbox](#exec_sandbox) |
| `forged_tools` | boolean | `true` | [forged_tools](#forged_tools) |
| `catalogs` | array of objects | `[]` (the built-in `axlr` catalog) | [catalogs](#catalogs) |
| `engines` | object | absent (`shared: false`, `required: false`); a clean install writes both true | [engines](#engines) |
| `ceremonies` | object | absent (`profile: auto`) | [ceremonies](#ceremonies) |
| `plan` | object | absent (session model, manual approval) | [plan](#plan) |
| `repair` | object | absent (repairs `underpass-ai/AXLR`) | [repair](#repair) |
| `jobs` | object | absent (`max_active: 2`) | [jobs](#jobs) |
| `jev` | object | absent (off) | [jev](#jev) |
| `trace_retention_days` | integer | absent (30) | [trace_retention_days](#trace_retention_days) |
| `trace_payloads` | boolean | `false` | [trace_payloads](#trace_payloads) |

Several integer keys use `0` for "the default": `prompt_tokens`, `turn_tool_calls`, `tool_failure_streak`, `repair.watch_minutes`, `repair.max_attempts`, `jobs.max_active`, `jev.timeout_ms`, `local_models[].stream_idle_seconds` and `local_models[].stream_max_minutes`. Their error messages give the range of an explicit value (`between 1 and 720`), but `0` is accepted and means the default. For `context_tokens` and `max_session_usd`, `0` means no limit.

### Model and appearance

#### model

String, a [model id](#model-identifiers). Default empty: the console opens without a model and you choose one with `/model`; startup sends no model request and creates no session until then. An OpenRouter id (`z-ai/glm-5.3-flash`) or the `id` of a [local model](#local_models) (`local/qwen3.8-27b`).

Refused: `invalid settings model`. Written by `/model` (Ctrl+Enter) and the setup assistant. `--model` overrides it for one launch, and a resumed session (`--session`, `-c`) keeps its own saved model.

```json
"model": "z-ai/glm-5.3-flash"
```

A model whose provider is unavailable at launch is not refused here: with no `OPENROUTER_API_KEY` and no `credentials.json` key, a session on an OpenRouter model is refused at its first request.

#### favorite_models

Array of [model ids](#model-identifiers), at most 50. `/model` lists them first. Ctrl+S in `/model` adds the selected model or removes it, and at 50 further additions are ignored. Refused: `invalid favorite model in settings.json`, `settings.json lists too many favorite models`.

```json
"favorite_models": ["z-ai/glm-5.3-flash", "local/qwen3.8-27b"]
```

#### reviewer_model

String, a [model id](#model-identifiers). Default empty: the session's model. The model of the fresh-context review that judges an `/incident` postmortem. Refused: `invalid reviewer_model in settings.json`.

```json
"reviewer_model": "anthropic/claude-haiku-5.5"
```

#### language

`"en"` (default) or `"es"`, exactly; `"es-ES"` or `"ES"` are refused here (`settings language must be en or es`). Changes interface labels only; prompts, tool results and saved conversations are not translated. Written by the setup assistant.

Precedence: `--lang` over `AXLR_LANG` over `language`. The flag and the variable are more lenient than the file: they are lower-cased, a `.UTF-8`-style suffix is dropped and `_` read as `-`, so `es_ES.UTF-8`, `es-MX` and `en-GB` work; anything that is neither English nor Spanish stops the launch with `unsupported language "…" (use en or es)`.

#### theme

One of `"auto"` (default), `"ink"`, `"aurora"`, `"paper"`, `"phosphor"`, `"editorial"`. Editorial is a light theme that also changes the layout (speaker labels, tool runs summarised in one line, the approval as a bottom sheet). Refused: `unknown TUI theme`. Written by `/theme`. `NO_COLOR` (any non-empty value) or `TERM=dumb` turn colour off whatever the theme says; see [appearance and language](console.md#appearance-and-language).

#### icons

`"safe"` (default), `"nerd-mono"` (needs a Nerd Font in the terminal) or `"ascii"`. Refused: `unknown TUI icon profile`. Written by `/theme` (`I`).

#### reduce_motion

Boolean, default `false`. Turns off animation. Written by `/theme` (`A`). A string such as `"yes"` is a type error (`invalid settings.json JSON`).

#### natural_writing

Boolean, default `false`, written only when `true`. Types a paste into the composer at a human pace, for recording demos; see `/natural-writing` in the [console guide](console.md). Written by `/natural-writing`. A string such as `"yes"` is a type error (`invalid settings.json JSON`).

#### notify

`"bell"` (default; also what an absent or empty value means), `"osc"` or `"off"`. How the console calls you back when a turn of ten seconds or more ends (not one you cancelled) and whenever an approval, plan, postmortem or repair card appears: `bell` rings the terminal bell, `osc` also sends an OSC 9 desktop notification (inside tmux it needs `allow-passthrough`), `off` stays silent. The terminal title is maintained regardless, unless `TERM` is `dumb`. Refused: `settings notify must be "bell", "osc" or "off"`.

### approvals

Object; absent means every tool call that needs a card asks for one, except the tools of an MCP server whose [entry](#plugin-entries) says `"approval": "auto"`. Read and written by the approval policy ([approval_settings.go](../tui/adapters/storage/approval_settings.go)).

| Key | Type | Default | Meaning |
|:--|:--|:--|:--|
| `autonomous` | boolean | `false` | Full autonomy: every known tool the work mode permits runs without a card. Set by `/autonomy on` and `F` on a card, cleared by `/autonomy off` |
| `allowed` | array of tool identities, or `null` | `null` | Exact tools that always run without a card, added by `L` on a card. `/approvals` lists them |
| `always_ask` | array of strings | absent (every rule) | The destructive list (decision K5a of the [lifecycle integration design](plans/2026-10-13-lifecycle-integration-design.md)): the rules that keep a card for a `local_exec` even under autonomy or a saved rule. Rule names: `delete-outside-workspace` (`rm`, `rmdir`, `mv`, `chmod`, `truncate`, `find -delete`, `xargs rm`… with a path outside the workspace, `~` included, or that remove the workspace itself; `cp`, `tee` and `dd of=` by the file they write; also inside a shell string, where each command, command substitutions and a subshell's included, is judged with the directory its `cd` left it in (a `cd` anywhere in a command counts, as in `bash -c "cd /etc && rm …"`, and so do `env -C` and `sudo -D`), a remover after a wrapper or handed to a shell (`timeout 60 rm`, `eval "rm …"`, `sh -c "rm …"`) as a call, a variable or a command substitution as a removed path by the outside paths the string names (`for d in /etc; do rm -rf $d`, `rm -rf $(find /var/log …)`), and a redirection by its target, scratch writes into `/tmp` included when quoted or after `cd /tmp`, so `cd <workspace> && echo x > /etc/hosts` asks and a path a command only reads does not; a redirection to `/dev/null`, `/dev/stdout`, `/dev/stderr` or `/dev/tty` writes nothing and asks nothing, and one into `/tmp` or `/var/tmp` by a plain path (letters, digits and `._-+@%,=:/`, no `..` segment), or `tee` there, writes a scratch file, private to the command under the exec sandbox, and asks nothing either; a path with `$`, a backquote, a quote or `..` still asks, as does deleting there, except under a confining exec sandbox, where each command's `/tmp` is its own and is discarded when it exits), `git-push`, `git-reset-hard`, `git-clean`, `git-branch-delete`, `git-rebase`, `network-write` (`curl`/`wget` with a method other than GET or a body, `gh pr create|merge`, `gh release`, `npm`/`cargo` publish, `docker push`, `kubectl apply|delete`, `terraform apply|destroy`, `helm install|upgrade`, deploys). The card says which rule asked. A shell that reads its script from stdin (no script file, or `-s`) is judged on it as on a `-c` string (until 30 November 2026 the stdin was not read, and `bash` with `rm -rf ~/x` on stdin ran without a card). A confining exec sandbox is `process` or `container`, or the settings' `exec_sandbox`: an execution sandbox with profile `none` runs commands on the host's `/tmp`, so deleting there asks (until 30 November 2026 any execution sandbox counted). Since 25 December 2026 `delete-outside-workspace` also reads an interpreter's inline code (`python3 -c`, `perl -e`, `node -e`, `ruby -e`, `php -r`…, on stdin, in a heredoc or inside a shell string): it asks when the code both deletes or moves files (`shutil.rmtree`, `os.remove`, `unlink`, `fs.rm`, `FileUtils.rm`, a string that runs `rm`…) and names a path outside the workspace or the home directory. Either alone asks nothing, so inline code that calls a program by its absolute path still runs. It reads text, not the language: a path built from pieces, a file the code only overwrites, and a script the model wrote and then runs keep no card. The boundary for those is the exec sandbox (`process` hides the homes and keeps the system read-only), not this list. Since the same day every rule also sees a command through what runs it (`timeout`, `setsid`, `stdbuf`, `nice`, `flock`, `watch`, `parallel`, `xargs`, `ssh`, `su -c`, `script -c`, `env -S`, `sudo NAME=value`…), through git's own options and `!` aliases (`git -C dir push`, `git -c alias.x='!rm …' x`), abbreviated long options, `curl -T`/`--json`/`-XPOST` and `gh api` with a method or fields. An empty list (`[]`) disables them all, and stays written: until 25 December 2026 the console took it for an absent one (in the console only since 21 November 2026: before, its approval wrapper applied every rule whatever the list said) |

Unknown keys inside `approvals` are kept, as at the top level. Work modes still restrict or refuse a call whatever these say; see [work modes](console.md#work-modes).

A tool identity is written with the Go field names, capitalised, exactly as the console saves it:

```json
"approvals": {
  "autonomous": false,
  "allowed": [
    {"Kind": "local", "LocalOperation": "read", "Plugin": {"PluginID": "", "ToolName": ""}},
    {"Kind": "plugin", "LocalOperation": "", "Plugin": {"PluginID": "kmp", "ToolName": "kmp_write_memory"}}
  ]
}
```

- `Kind` `local` takes a `LocalOperation` of `read`, `write`, `edit`, `exec`, `search` or `list`, and an empty `Plugin`.
- `Kind` `plugin` takes a `Plugin` with a `PluginID` (`^[A-Za-z][A-Za-z0-9_-]*$`, the MCP registration id) and a `ToolName` (`^[A-Za-z0-9_.-]+$`, at most 128 characters), and an empty `LocalOperation`.
- `Kind` `host` (AXLR's own bookkeeping tools) cannot be always-allowed and is refused.

The empty fields may be omitted when you write the file by hand. Refused: `invalid approved tool identity in settings.json`.

#### approvals.json (legacy)

`<dir of mcp.json>/approvals.json` held these choices before they moved into `settings.json`. It is read only while `settings.json` has no `approvals` section; the next change (`/autonomy`, `L`, `F`) writes the section into `settings.json`, and `approvals.json` is left in place and not read again. Its format is strict: `{"version": 1, "autonomous": false, "allowed": [ … ]}` with the same identities, no other key, version 1, a regular file (not a link) of at most 64 KiB. An invalid one stops the launch (`invalid approval settings file`, `invalid approved tool identity`).

### Context and budget

#### context_tokens

Integer. Absent or `0`: no cap. Otherwise from 4,096 to 16,777,216 (`settings context_tokens must be between 4096 and 16777216`). The context window the console assumes for **every** model: a local model's own `context_tokens` applies when it is smaller; a remote model, whose window is otherwise unknown, is treated as having this window. It therefore also bounds the remote [prompt budget](#prompt_tokens) and, with [`ceremonies.profile: auto`](#ceremonies), a cap of 65,536 or less makes remote sessions compact too. See [local models](console.md#local-models) and [model context](console.md#model-context).

```json
"context_tokens": 65536
```

#### prompt_tokens

Integer. Absent or `0`: 75,000. Otherwise from 16,384 to 16,777,216 (`settings prompt_tokens must be between 16384 and 16777216`). The cap, in tokens, of a request's whole context (guidance, tool schemas and messages) for a model without a known window (every OpenRouter model), counted by the console with one tokenizer (tiktoken's `o200k`) for every model (decision D10 of the [lifecycle integration design](plans/2026-10-13-lifecycle-integration-design.md)); a local model's cap is its window without its `max_output_tokens` and margin, or three quarters of the window without `max_output_tokens` ([local_models](#local_models)). Under the cap nothing is dropped or compacted, so the provider's prompt cache keeps its prefix; the per-result excerpt bounds still derive from this value at the bytes per token measured for the model (2.44 until five requests are measured). A request that would exceed the cap stops the turn, closes the session's MADE instance and continues the prompt in a successor session whose first prompt recalls the predecessor's memory (`ws:<predecessor>`) and carries a note of what was done: the files written, the commands run with their exit codes and the last thing the model said. The successor takes the whole request, with the messages sent while it was worked on. A request that reaches the cap in five sessions in a row stops with an error, and so does a prompt that exceeds the cap by itself; the footer says so and the previous session stays readable. 75,000 stays under the 100K prompt tokens above which Claude Haiku 5.5 costs five times as much. Local models use their window instead. See [model context](console.md#model-context).

#### turn_tool_calls

Integer. Absent or `0`: 32. Otherwise from 8 to 256 (`settings turn_tool_calls must be between 8 and 256`): below 8 a turn cannot read, edit and check; above 256 one turn could spend a session's budget without you. The tool calls one ordinary turn may make before it pauses; ceremony steps reset the allowance as they advance. Applies to repair, improvement and plan worker sessions as well.

#### tool_failure_streak

Integer. Absent or `0`: 3. Otherwise from 2 to 32 (`settings tool_failure_streak must be between 2 and 32`): one failure is a mistake a model can correct, and past 32 the turn's default allowance goes to one loop. How many answers in a row whose calls of one tool all failed alike end an `axlr-tui --exec` run: it ends `failed` with `tool loop: …` as its error and a `WARN` line in the app log, instead of spending the turn's allowance. The console, where you read each failure, never stops on it. See [the runtime contract](runtime-contract.md#budget-per-execution).

#### max_session_usd

Number, in dollars. Absent or `0`: no limit. Otherwise up to 10,000 (`settings max_session_usd must be between 0 and 10000 dollars`; a larger value is almost certainly a typo). Once a session's known cost reaches it, the console sends no further request. Each session has its own account, worker sessions included. `+` in `/usage` grants one more `max_session_usd` to the current session only, without touching the file. See [cost and budget](console.md#cost-and-budget).

```json
"max_session_usd": 5
```

### local_models

Array of at most 16 objects (`settings.json lists too many local models`): model servers that `/model` lists beside OpenRouter's catalog. By default an entry is an OpenAI-compatible chat completions server (llama.cpp, vLLM, Ollama, LM Studio); with `api` it is instead the Anthropic Messages API or the OpenAI Responses API, spoken natively since 23 October 2026, so reasoning across tool calls, prompt caching and usage no longer depend on OpenRouter's translation. With at least one entry `OPENROUTER_API_KEY` is optional. Written by the setup assistant, which adds or replaces the entry with the same `id`.

| Key | Type | Default | Limits and meaning |
|:--|:--|:--|:--|
| `id` | string | required | A [model id](#model-identifiers), unique in the list (`settings local_models lists <id> twice`). What the session saves and `/model` shows; the `local/` prefix is a convention that keeps it apart from OpenRouter ids. A session an entry served is refused once the entry is gone, instead of going to OpenRouter with its transcript, until you put it back or choose a model with `/model` (since 25 December 2026). Must not also be a key of [`models`](#models-per-model-openrouter-options) |
| `name` | string | the `id` | Display name: valid UTF-8, at most 200 bytes, no line breaks |
| `url` | string | required | The server's base URL, such as `http://127.0.0.1:8080/v1`. Absolute `http` or `https`, with a host, without user info, query or fragment. Trailing slashes are dropped and the endpoint of the `api` appended: `/chat/completions` for `chat`, `/v1/messages` for `anthropic` (`/messages` when the url already ends in `/v1`), `/responses` for `responses` |
| `model` | string | the `id` | A [model id](#model-identifiers): the name sent to the server. vLLM needs its `--served-model-name`; llama.cpp ignores it; Anthropic and OpenAI need their own ids (`claude-sonnet-5-5`, `gpt-5`) |
| `api` | string | `"chat"` | The protocol: `chat` (OpenAI chat completions, what every local server speaks), `anthropic` (the Anthropic Messages API) or `responses` (the OpenAI Responses API). Anything else: `settings local_models <id> api must be chat, anthropic or responses`. See [native APIs](#native-apis) |
| `api_key_env` | string | none | Name of the environment variable holding the server's key (`^[A-Za-z_][A-Za-z0-9_]*$`). When the variable is set the key is sent as a bearer token, or as `x-api-key` for `anthropic` |
| `context_tokens` | integer | required | From 4,096 to 16,777,216: the window the console respects for this model, which may be smaller than the server's own. The top-level `context_tokens` lowers it further |
| `max_output_tokens` | integer | `0` (no limit sent) | At least 256: the most tokens a reply may take, reasoning included. It is sent with every request (`max_tokens`, or `max_output_tokens` for `responses`), and the window reserves it, so a request's whole context may reach `context_tokens` − `max_output_tokens` − the margin. Without it nothing is known of the replies: the prompt may take three quarters of the window, and an `anthropic` entry sends its default of 32,000. A reply that reaches the limit is cut, a tool call in it included, so leave room for the largest file the model writes in one call. A server that refuses the parameter needs an entry without it |
| `context_margin_tokens` | integer | `0` (a 64th of the window, at most 8,192) | Tokens kept free on top of `max_output_tokens` for the difference between the console's token count and the server's. Needs `max_output_tokens`; the two must leave at least a quarter of `context_tokens` for the prompt |
| `tools` | boolean | `true` | `false` hides the model from `/model`: AXLR needs native tool calls and does not degrade without them |
| `stream` | boolean | `true` | `false` asks for whole replies instead of a stream, for servers whose streaming tool-call parser leaks calls as text |
| `thinking` | boolean | unset | `false` turns the model's thinking configuration off: for `chat` it sends `chat_template_kwargs: {"enable_thinking": false}`; for `anthropic` it sends no `thinking` object (needed for models before Claude 4.6, which do not accept adaptive thinking); for `responses` it sends no `reasoning` and asks for no encrypted reasoning (needed for a model without reasoning, which refuses the parameter). Unset and `true` both leave the default described under [native APIs](#native-apis) |
| `effort` | string | unset | The reasoning effort a `responses` entry asks for: `none`, `minimal`, `low`, `medium`, `high`, `xhigh` or `max`, sent as `reasoning.effort`. Unset leaves the server's default. Two entries may name one `model` with different efforts, each under its own `id`. Refused on another `api` (`settings local_models <id> effort needs api responses`) and with `thinking: false` (`… sets effort with thinking false`) |
| `stream_idle_seconds` | integer | `0` (600) | Seconds without a byte before the stream is abandoned; `0` to 3,600 |
| `stream_max_minutes` | integer | `0` (60) | Minutes a whole reply may take; `0` to 720 |

The long stream defaults are deliberate: a cold prefill of a long prompt on a local GPU takes minutes before the first token, and decoding runs at a few tokens per second.

Refusals while reading the file: `settings local_models entry has an invalid id`, `settings local_models <id> has an invalid name`, `… url must be an absolute http(s) URL without credentials, query or fragment`, `… has an invalid model`, `… api must be chat, anthropic or responses`, `… api_key_env must be an environment variable name`, `… context_tokens must be between 4096 and 16777216` (also when it is missing), `… max_output_tokens must be at least 256`, `… context_margin_tokens must be positive and needs max_output_tokens`, `… max_output_tokens and context_margin_tokens must leave a quarter of context_tokens for the prompt`, `… effort needs api responses`, `… effort must be one of max, xhigh, high, medium, low, minimal, none`, `… sets effort with thinking false`, `… stream_idle_seconds must be between 1 and 3600`, `… stream_max_minutes must be between 1 and 720`.

Two more rules are checked when the launch connects to the server, and stop it:

- **Plain `http` only on loopback.** A URL whose host is `localhost`, an address in `127.0.0.0/8` or `::1` may use `http`; any other host must use `https` (`model endpoint must use https unless it is a loopback address`), so a key never crosses the network unencrypted.
- **A key off loopback.** A non-loopback server needs a key: an `api_key_env` naming a variable that is set and not blank. Without one the launch fails, naming the variable when `api_key_env` is given (`local model <id>: … (set <VAR>)`). A loopback server needs no key and gets no `Authorization` header unless its variable holds one.

Every `api_key_env` variable, like `OPENROUTER_API_KEY`, is a **model key**: it is redacted from diagnostics and the app log, never passed to the local commands the model runs, and refused as a source for plugins (see [env and env_from](#env-and-env_from)).

```json
"local_models": [
  {
    "id": "local/qwen3.8-27b",
    "name": "Qwen3.8-27B (llama.cpp)",
    "url": "http://127.0.0.1:8080/v1",
    "context_tokens": 65536
  },
  {
    "id": "local/gemma-4-31b",
    "name": "Gemma 4 31B (vLLM)",
    "url": "http://127.0.0.1:8082/v1",
    "model": "gemma-4-31b",
    "context_tokens": 65536,
    "stream": false,
    "thinking": false
  },
  {
    "id": "anthropic/sonnet",
    "url": "https://api.anthropic.com",
    "model": "claude-sonnet-5-5",
    "api": "anthropic",
    "api_key_env": "ANTHROPIC_API_KEY",
    "context_tokens": 200000
  },
  {
    "id": "openai/gpt",
    "url": "https://api.openai.com/v1",
    "model": "gpt-5",
    "api": "responses",
    "api_key_env": "OPENAI_API_KEY",
    "context_tokens": 400000
  }
]
```

Serving is outside AXLR; [local models](console.md#local-models) lists the server flags native tool calls need, and [troubleshooting](troubleshooting.md#local-models) has a smoke test.

#### Native APIs

An entry with `api: "anthropic"` or `api: "responses"` reaches the provider directly, through [adapters/anthropic](../adapters/anthropic) or [adapters/openai](../adapters/openai), with the same tools, approvals, context cap and usage ledger as any other model. What each protocol sends and reads:

| | `anthropic` | `responses` |
|:--|:--|:--|
| Request | `POST <url>/v1/messages`, headers `x-api-key` and `anthropic-version: 2023-06-01`; `max_tokens` 32,000 | `POST <url>/responses`, header `Authorization: Bearer`; `store: false`, so the provider keeps no state and AXLR's history is the record |
| Messages | The system prompt as the top-level `system` with a cache breakpoint on its last block, and the request's `cache_control` for the automatic breakpoint; every tool result of a turn in one `user` message, as the API requires | Every message an `input` item; a tool result a `function_call_output` |
| Tools | `name`, `description`, `input_schema` | `type: function`, `name`, `description`, `parameters` |
| Reasoning | `thinking: {type: adaptive, display: summarized}` so the console shows it as it streams, and `block_binding.prefix_mismatch_behavior: drop_block` under the beta `thinking-binding-controls-2026-08-01`, since AXLR cuts its history at the context cap and an account enforced on preserved thinking would otherwise refuse a replayed block (HTTP 400 `Invalid signature in thinking block`). The signed `thinking` and `redacted_thinking` blocks go back first in their assistant message, unmodified, for the rest of the turn | `reasoning: {summary: auto}`, with the entry's `effort` when it names one, and `include: ["reasoning.encrypted_content"]`; the reasoning items go back before their turn's message and function calls, unmodified. An item without encrypted content is not kept, since a stateless request could not send it back |
| Usage | `input_tokens` plus the cache reads and writes as the prompt, `cache_read_input_tokens` as cached, `cache_creation_input_tokens` as cache writes; no cost and no separate count of thinking tokens | `input_tokens`, `cached_tokens`, `output_tokens`, `reasoning_tokens`; no cost |
| Stop | `end_turn` → `stop`, `tool_use` → `tool_calls`, `max_tokens` → `length` with the output-limit note; a `refusal` keeps its category and explanation in the answer | `completed` → `stop` or `tool_calls`; `incomplete` for `max_output_tokens` → `length` with the note; a refusal part keeps its text in the answer |
| Errors | HTTP status and the error type (`overloaded_error` is HTTP 529, retried later like a rate limit); a bare `model: <id>` message is an unknown model | HTTP status and the string code: `insufficient_quota` under HTTP 429 is reported as no credits, not as a rate limit |

The provider reports no cost, so the [usage ledger](console.md#usage) counts these requests as unknown cost, never $0, as it does for every local server. A mid-conversation system message, which Anthropic alternation forbids, is sent as user text. The adapters' unit tests replay recorded streams; the shapes above were checked against the providers' documentation of October 2026 and not yet against the live services.

### routing

Object; absent means none. The routing an execution takes when it brings none: an `axlr-tui --exec` or `--decide` run without `--routing`, and a service session created without `routing`. A session that already has a routing keeps its own. The console applies no default routing to the sessions it creates; a session that took a routing from `--exec` or `CreateSession` keeps routing its requests when the console opens it. The object is the runtime contract's [routing per execution](runtime-contract.md#routing-per-execution), read as strictly: an unknown field, an unknown `objective`, no candidate or one named twice refuse the file (`settings routing: …`). Source: [user_settings_routing.go](../tui/adapters/storage/user_settings_routing.go).

| Field | Type | Default | Meaning |
|:--|:--|:--|:--|
| `candidates` | array of strings | required, 1 to 8 | The models an execution may ask: `local_models` ids or OpenRouter ids |
| `objective` | `"cost"` \| `"latency"` \| `"quality-first"` | required | How the candidates are ranked for each request |
| `allow_remote_providers` | boolean | `true` | `false` keeps every request on this machine: only `local_models` entries whose `url` names a loopback address (`localhost`, `127.0.0.1`, `::1`) may be asked. A server elsewhere on the network, such as another node of a cluster, and a native API entry count as remote. Jev, which answers at TypeSafe, is off for such a session (until 30 November 2026 its final check still sent the turn there) |
| `max_context_tokens` | integer | `0` (none) | A cap on every request's context on top of each model's own; past every candidate's cap the turn continues in a successor session |
| `max_request_usd` | number | `0` (none) | A ceiling on one request's expected cost; a candidate over it, or whose cost cannot be told yet, is not asked |

```json
"routing": {"candidates": ["qwen3.8-flash-next", "anthropic/claude-haiku-5.5"], "objective": "cost", "allow_remote_providers": true}
```

The ranking learns from `<state>/model-stats.json`, which every request of every console and service of the install feeds, routed or not.

### models (per-model OpenRouter options)

Object mapping an exact OpenRouter model id to request options, at most 64 entries (`settings models lists more than 64 models`). The key is the exact id a request names, suffix included: an entry for `z-ai/glm-5.3-flash` does not apply to `z-ai/glm-5.3-flash:nitro`. The entry is added to every OpenRouter request for that model: the session's, a plan's, its workers' and the reviewer's. Without an entry a request carries none of these fields and OpenRouter chooses. Source: [user_settings_models.go](../tui/adapters/storage/user_settings_models.go).

Validation is strict, because a misspelt key would otherwise leave routing as it was without a word. Entries are checked in id order, so the first error is stable. Every refusal begins `settings models <id>` and names the key path (`provider.sort.by`):

- the id must be a [model id](#model-identifiers) and must not be the `id` of a `local_models` entry (`settings models <id> is a local model; provider, reasoning, max_tokens and stream_idle_seconds apply only to OpenRouter; set stream_idle_seconds in its local_models entry`);
- the entry, and every nested object, must be a JSON object whose keys are all known; key names are case-sensitive here;
- no value may be `null` (`… must not be null`).

An entry holds up to three keys:

| Key | Type | Meaning |
|:--|:--|:--|
| `provider` | object | OpenRouter's [provider routing](https://openrouter.ai/docs/features/provider-routing), sent as written; keys below |
| `reasoning` | object | OpenRouter's [reasoning](https://openrouter.ai/docs/use-cases/reasoning-tokens) object; keys below |
| `max_tokens` | integer | Caps the completion: a whole number from 1 to 1,000,000 |
| `stream_idle_seconds` | integer | Seconds an OpenRouter stream may send nothing before it is cut: 1 to 300. Absent: 300, the length a stream may last. Not sent to OpenRouter. Until 22 October 2026 the limit was a fixed 60 seconds, and Claude Haiku 5.5, silent for a minute before a large write, was cut on every attempt ([#167](https://github.com/underpass-ai/AXLR/issues/167)) |

`provider` keys:

| Key | Accepted value |
|:--|:--|
| `order`, `only`, `ignore` | A list of 1 to 64 provider slugs, as openrouter.ai lists a model's endpoints. Each slug non-empty, at most 200 bytes, without surrounding spaces or control characters. An empty list is refused: it orders nothing, and in `only` it would refuse every provider |
| `allow_fallbacks`, `require_parameters`, `zdr` | `true` or `false` |
| `data_collection` | `"allow"` or `"deny"` |
| `quantizations` | A non-empty list of `int4`, `int8`, `fp4`, `mxfp4`, `nvfp4`, `fp6`, `fp8`, `mxfp8`, `fp16`, `bf16`, `fp32`, `unknown` |
| `sort` | `"price"`, `"throughput"` or `"latency"`; or an object `{"by": <one of those>, "partition": <name>}` where `by` is required and `partition` is a non-empty name passed through as OpenRouter defines it |
| `preferred_min_throughput` | A number ≥ 0 (tokens per second) |
| `preferred_max_latency` | A number ≥ 0 (seconds) |
| `max_price` | An object with any of `prompt`, `completion`, `request`, `image`, each a number ≥ 0 in dollars (per million tokens for `prompt` and `completion`): a ceiling an endpoint must not exceed |

`reasoning` keys:

| Key | Accepted value |
|:--|:--|
| `effort` | `"max"`, `"xhigh"`, `"high"`, `"medium"`, `"low"`, `"minimal"` or `"none"` |
| `max_tokens` | A whole number from 1 to 1,000,000; not together with `effort` (`… reasoning sets both effort and max_tokens; OpenRouter takes one of them`) |
| `exclude`, `enabled` | `true` or `false` |

The levers on price and speed are `provider.sort: "throughput"`, `provider.max_price.completion`, `provider.ignore` and the `:nitro` suffix. On 8 October 2026 `z-ai/glm-5.3-flash` without preferences went to OpenInference at $3.109 per million output tokens and about 19 tokens per second, while InferenceNet served it at $0.50 and up to 177 tokens per second. `sort: "price"` is accepted but OpenRouter does not document which price it sorts by. [Per-model request options](console.md#per-model-request-options) tells the whole case.

```json
"models": {
  "z-ai/glm-5.3-flash": {
    "provider": {"sort": "throughput", "ignore": ["openinference"], "max_price": {"completion": 1}},
    "reasoning": {"effort": "low", "exclude": true},
    "max_tokens": 8192
  },
  "anthropic/claude-haiku-5.5": {
    "reasoning": {"max_tokens": 2048}
  }
}
```

### Tools and safety

#### exec_sandbox

Object; absent means off, but the setup assistant writes `mode: auto` on Linux (since 12 November 2026), with the build and package caches of your home that exist (`~/.cache`, created when it is missing, or `$XDG_CACHE_HOME`, `~/go/pkg/mod` or `$GOMODCACHE`, `~/.cargo/registry`, `~/.npm`) in `writable`; a section already set is kept. Confines every `local_exec`, and every check, forge and git command the console runs through the same runtime, under bubblewrap on Linux. Source: [user_settings_sandbox.go](../tui/adapters/storage/user_settings_sandbox.go), [run_sandbox.go](../tui/cmd/axlr-tui/run_sandbox.go).

| Key | Type | Default | Meaning |
|:--|:--|:--|:--|
| `mode` | `"off"` \| `"auto"` \| `"required"` | `"off"` (also for `""`) | `auto` confines when the platform can and runs commands unconfined otherwise, saying why on stderr and in the header; `required` refuses every local command when it cannot confine |
| `network` | boolean | `true` | `false` gives confined commands an empty network namespace, which also stops `git push` and `gh` in `/repair` and `/improve` |
| `writable` | array of strings | `[]` | Paths outside the workspace that confined commands may write, such as build caches. At most 32; each absolute, already clean (`/tmp/../etc` is refused) and not `/` |

Refused while reading: `settings exec_sandbox.mode must be off, auto or required`, `settings exec_sandbox.writable lists more than 32 paths`, `settings exec_sandbox.writable "<path>" must be a clean absolute path other than the root`. When the mode is not `off`, the launch also checks that each `writable` path exists (`exec_sandbox.writable <path>: …`). Absent stays `off` for a settings file written by hand, because a read-only home breaks common checks until their caches are listed; the setup assistant lists the caches it finds. See [exec sandbox](console.md#exec-sandbox).

```json
"exec_sandbox": {
  "mode": "auto",
  "network": true,
  "writable": ["/home/you/.cache/go-build", "/home/you/go/pkg/mod"]
}
```

#### forged_tools

Boolean, default `true` (absent means on; an explicit `false` is kept when other keys are saved). `false` offers the model none of `axlr_forge_tool`, `axlr_run_tool` and `axlr_remove_tool`, nor `axlr_catalog` and `axlr_install_tool`, and `/tools` is refused. See [forged tools](console.md#forged-tools).

#### catalogs

Array of objects; absent means the built-in official catalog alone. Each entry is a catalog of pre-forged tools the console reads for `/tools`, `axlr_catalog` and `axlr_install_tool` (decision D1 of the [tool registry design](plans/2026-10-16-tool-registry-design.md)): a static, signed `index.json` plus the files of each tool. Source: [catalog_settings.go](../tui/adapters/storage/catalog_settings.go), [client.go](../tui/adapters/catalog/client.go).

| Key | Type | Default | Meaning |
|:--|:--|:--|:--|
| `name` | string | required | 1-32 lowercase letters, digits, `_` or `-`, starting with a letter; unique. `/tools install <name> --from <catalog>` and `axlr_install_tool`'s `catalog` name it, and the cache lives under `<state>/axlr/catalog/<name>/` |
| `url` | string | required (optional for `axlr`) | The absolute URL of the catalog's `index.json`, `https` anywhere or `http` on this machine's loopback (a local mirror). Manifests and files are fetched relative to it |
| `public_key` | string | required (optional for `axlr`) | The catalog's minisign public key, the base64 line of its `.pub` file (`RWQ…`). The index is read only when `index.json.minisig` beside it verifies with this key: an unsigned index is never read, from any catalog |
| `api_url` | string | absent | The origin of the catalog's registry, the publish API that `/tools enroll` and `/tools publish` send signed requests to (`https://api.staging.underpassai.com` for the staging registry), `https` anywhere or `http` on the loopback, without a path's query. Absent, the catalog takes no uploads and the two commands say so. Reads never use it |
| `enabled` | boolean | `true` | `false` keeps the entry but reads nothing from it |

The official catalog, named `axlr` at `https://registry.underpassai.com/index.json`, is built in and cannot be removed: an entry named `axlr` overrides its `url` (a mirror), `public_key` or `api_url`, or disables it with `enabled: false`. Its public key (the registry's production minisign key, first release of 18 October 2026) ships with the console, and its `api_url` is `https://api.registry.underpassai.com`. Refused while reading: `settings catalogs name "…" must be …`, `settings catalogs <name> needs a url`, `settings catalogs <name> needs a public_key: an unsigned index is never read`, `settings catalogs <name>: url must use https (http only on the loopback)`, `settings catalogs <name>: api_url must use https (http only on the loopback)`, `settings catalogs lists <name> twice`, and at most 16 entries.

```json
"catalogs": [
  {"name": "axlr", "public_key": "RWRheGxyZG9jc4IpcKOE7GUurQdesELtiL2GWej6/lWjlsg3t+4iHGjd"},
  {"name": "acme", "url": "https://tools.intranet.acme/index.json", "public_key": "RWRhY21lZG9jc7JU8iG+4Xf85Q3Rspj1ARuikOVIzFzTP10NHeP42at5", "api_url": "https://api.tools.intranet.acme"}
]
```

A catalog's index is cached once verified and read from the cache for a day; `/tools update` fetches it again. A fetch or a signature that fails leaves the cache as it was and is reported as a warning in `/tools` and `axlr_catalog`. See [installing catalog tools](console.md#installing-catalog-tools) and [publishing a tool to a catalog](console.md#publishing-a-tool-to-a-catalog); the client key the publish commands sign with lives at `<state>/axlr/registry/client.key`.

### Engines, ceremonies and jobs

These keys matter only when the MCP registrations with the ids [`kmp` and `made`](#the-kmp-and-made-ids) are connected.

#### engines

| Key | Type | Default | Meaning |
|:--|:--|:--|:--|
| `required` | boolean | `false` | Refuse to start without KMP and MADE connected (decision A2): a launch that lacks one installs and configures it first, without a question, and stops with a message naming `axlr-tui setup` when that fails. A clean install writes `true` |
| `shared` | boolean | `false` | Run one KMP and one MADE process per identical launch (same command, arguments and whole environment) for every console of the user, through a small daemon and a private unix socket, instead of one per console. Unix only |

See [shared engines](console.md#shared-engines). Source: [user_settings_engines.go](../tui/adapters/storage/user_settings_engines.go).

#### ceremonies

| Key | Type | Default | Meaning |
|:--|:--|:--|:--|
| `profile` | `"auto"` \| `"standard"` \| `"compact"` | `"auto"` | The profile of the driven ceremonies. `auto` is compact when the session model's known window is at most 65,536 tokens: a local model's window, or the top-level `context_tokens` cap for any model. An OpenRouter model without a cap has no known window and gets `standard` |

Refused: `settings ceremonies.profile must be auto, standard or compact`. See [the compact profile](ceremonies.md#the-compact-profile-for-small-models).

#### plan

| Key | Type | Default | Meaning |
|:--|:--|:--|:--|
| `model` | string | `""` (the session's model) | The model that decomposes a brief in `/plan`: a [model id](#model-identifiers), or `"session"`, which means the session's model as well |
| `auto_approve` | boolean | `false` | Start a verified plan without your approval |

Refused: `settings plan.model must be a model id or session`. If `plan.model` is an OpenRouter model and there is no OpenRouter key, the launch says so on stderr (`plan.model <id> needs OPENROUTER_API_KEY; /plan uses the session model`) and uses the session's model. The default was `z-ai/glm-5.3-flash` until 9 October 2026, when its decompose request took 138 seconds. See [plans](ceremonies.md#plans-atomic-tasks-for-small-models).

#### repair

Configures `/repair`, the agent's self-repair (`axlr_request_repair`), `/improve` and `--repair`/`--improve`. `/improve` uses `repository`, `directory`, `watch_minutes` and `about`; `auto_merge` never applies to an improvement.

| Key | Type | Default | Limits and meaning |
|:--|:--|:--|:--|
| `repository` | string | `"underpass-ai/AXLR"` | `owner/name`, each part made of letters, digits, `-`, `_` and `.`. The repository the console may repair |
| `directory` | string | `<data>/repairs` | Absolute path where clones are made |
| `auto_merge` | boolean | `false` | Merge a green repair pull request without you |
| `watch_minutes` | integer | `0` (45) | How long one round of checks may take; `0` to 720 |
| `about` | string | `project:<name>` | The KMP project scope of repairs: the repository name with its case (`underpass-ai/AXLR` gives `project:AXLR`). Not validated |
| `autonomous` | boolean | `true` | Let a repair session the agent started run local tools in its clone without a card. The reproduction command and the merge always wait for you; an explicit `false` is kept on save |
| `max_attempts` | integer | `0` (2) | Repair sessions one failure may start; `0` to 5 |
| `install` | boolean | `false` | Replace the running `axlr-tui` with the repaired build once its pull request merges, without the panel's `i` |

Refused: `settings repair.repository must be owner/name`, `settings repair.directory must be an absolute path`, `settings repair.watch_minutes must be between 1 and 720`, `settings repair.max_attempts must be between 1 and 5`. See [self-repair](ceremonies.md#self-repair-the-console-drives-the-pull-request).

```json
"repair": {
  "repository": "underpass-ai/AXLR",
  "directory": "/home/you/repairs",
  "auto_merge": false,
  "watch_minutes": 45,
  "about": "project:AXLR",
  "autonomous": true,
  "max_attempts": 2,
  "install": false
}
```

#### jobs

| Key | Type | Default | Meaning |
|:--|:--|:--|:--|
| `max_active` | integer | `0` (2) | Repair and improvement sessions active at once across every console that shares `<state>/repairs.json`, whoever started them; `0` to 8 |

Refused: `settings jobs.max_active must be between 1 and 8`. Each job runs a model session and its checks in its own clone; eight at once were already more than one machine held on 9 October 2026. See [jobs and the merge queue](ceremonies.md#jobs-and-the-merge-queue).

### jev

TypeSafe Jev, an external judgement model, reached through OpenRouter by default or at TypeSafe's own API. Absent, or with both switches off, nothing is sent to either; nor is anything for a session whose routing has `allow_remote_providers: false` (until 30 November 2026 its final check still was). Source: [user_settings.go](../tui/adapters/storage/user_settings.go), [typesafe/provider.go](../tui/adapters/typesafe/provider.go), [typesafe/client.go](../tui/adapters/typesafe/client.go).

| Key | Type | Default | Limits and meaning |
|:--|:--|:--|:--|
| `tool` | boolean | `false` | Offer the model `axlr_judge` |
| `final_check` | boolean | `false` | Ask Jev, once per request, whether the final answer completes it |
| `final_threshold` | number | `0` (0.5) | From 0 up to but not including 1: the probability below which a final answer goes back to the model. `0` means the default 0.5 |
| `provider` | string | `""` (`openrouter`) | How Jev is reached: `openrouter` (`POST https://openrouter.ai/api/v1/systemone` with `OPENROUTER_API_KEY`) or `typesafe` (`POST https://api.typesafe.ai/v1/systemone` with `TYPESAFE_API_KEY`) |
| `model` | string | `""` (`jev-1.14` through OpenRouter, `jev-1.14.0` at TypeSafe) | The pinned Jev version, sent as written: 1 to 64 letters, digits, `.`, `_` or `-`, and not a `-latest` alias. The two providers name versions differently, and AXLR does not turn one id into the other: OpenRouter serves `jev-1.14` (as `typesafe/jev-1.14`), not `jev-1.14.0` |
| `timeout_ms` | integer | `0` (20,000) | One request's timeout; `0`, or 1,000 to 60,000 |
| `judge_policy` | string | `""` (legacy) | How the final check and the settlement ask Jev: `legacy` or `axlr-v2` ([AXLR v2](jev-v2-integration.md)). Turns nothing on |
| `v2_supersede` | boolean | `false` | Under `axlr-v2`, ask whether a settled memory replaces a recalled one; for evaluation only |

Refused while reading: `settings jev.provider must be openrouter or typesafe, not "…"`, `settings jev.final_threshold must be between 0 and 1`, `settings jev.timeout_ms must be between 1000 and 60000`, `settings jev.judge_policy must be legacy or axlr-v2, not "…"`, `settings jev.v2_supersede needs jev.judge_policy axlr-v2`.

Nothing else about Jev stops a launch, since several unattended consoles can share one settings file. With either switch on, a missing key or a model that cannot be asked for leaves Jev off for the launch and says why on stderr: `Jev is off: no API key for Jev: OPENROUTER_API_KEY is not set (set it, or set jev.provider to "typesafe" to use TYPESAFE_API_KEY)`, or `Jev is off: jev.model must be a pinned version such as jev-1.14`. (Until 30 November 2026 Jev reached TypeSafe only, and a missing `TYPESAFE_API_KEY` or a bad `model` stopped the launch.) With Jev on, the launch says on stderr where the questions and final answers go and with which key: `Jev enabled (jev-1.14, OPENROUTER_API_KEY): questions and final answers are sent to TypeSafe through OpenRouter`. Through OpenRouter, Jev takes the key the models take: `OPENROUTER_API_KEY`, else the one in [`credentials.json`](#credentialsjson). A refused key or no credits (HTTP 401, 402 or 403) stops Jev for the rest of the launch and says so once after the turn. So does an OpenRouter client error (a 4xx other than 408 or 429) whose message names `model`, which is how OpenRouter answers an id it does not route: `Jev is unavailable for the rest of this console: OpenRouter HTTP <status>: <its message>; …`. Any other failure fails that one judgement.

Each answer must name the model asked. At TypeSafe the answer's `model` equals `model`. Through OpenRouter it may also be `typesafe/` followed by `model`, or that and `-` and an eight-digit date of the snapshot that served (`typesafe/jev-1.13-20260917` for `jev-1.13`); any other answer fails the judgement. See [Jev](console.md#jev-an-external-judge-off-by-default).

A file written before `provider` existed, such as `{"model": "jev-1.13.0"}`, still loads, and now asks OpenRouter for `jev-1.13.0`. Add `"provider": "typesafe"` to keep asking TypeSafe with that id, or set `"model": "jev-1.14"` to use OpenRouter's.

```json
"jev": {"tool": true, "final_check": true, "final_threshold": 0.5, "provider": "openrouter", "model": "jev-1.14", "timeout_ms": 20000}
```

```json
"jev": {"tool": true, "final_check": true, "final_threshold": 0.5, "provider": "typesafe", "model": "jev-1.14.0", "timeout_ms": 20000}
```

### Diagnostics

#### trace_retention_days

Integer. Absent: 30. `0` keeps every trace. Otherwise up to 36,500 (`settings trace_retention_days must be between 0 and 36500`); an explicit `0` is kept on save. A launch with the default trace silently deletes what earlier launches left in `<state>/logs/` once unchanged for this many days: `trace-<pid>-<n>.jsonl` files and payload captures. A trace chosen with `--trace-file`, the current launch's files and the app log are never deleted.

#### trace_payloads

Boolean, default `false`. `true` stores redacted HTTP request and response bodies, prompts and tool results included, in a private directory beside the trace on every launch. `--trace-payloads` or `--trace-payloads=false`, when given, decides for that launch either way. Capture became opt-in after the default `logs/` directory held 295 MB of bodies on 9 October 2026. See [diagnostics and privacy](console.md#diagnostics-and-privacy).

### Flags and environment

Command-line flags and environment variables win over `settings.json` for one launch and never change it.

| Flag | Overrides or adds |
|:--|:--|
| `--model ID` | `model`, for this launch. With `--session` it must equal the saved session's model |
| `--lang en\|es` | `AXLR_LANG` and `language` |
| `--trace-payloads[=true\|false]` | `trace_payloads`, either way, when present |
| `--trace-file PATH` | The default trace path; retention does not apply to it |
| `--mcp-config PATH` | The MCP configuration (absolute, must exist) and the directory of `approvals.json`, `engines/` and `plugins/`; not `settings.json` |
| `--plugin PATH` | Adds an MCP manifest for this launch, with purpose `tools` and approval `manual`; not saved |
| `--plugin-env-from ID:KEY=HOST_VAR` | Child environment for a `--plugin` server; refuses `OPENROUTER_API_KEY` and every `api_key_env` as `HOST_VAR`, and an `ID` no `--plugin` registers |
| `--root`, `--session`, `-c`/`--continue`, `--repair`, `--improve` | Choose the workspace and session; not configuration. `--repair` and `--improve` use the `repair` section |
| `--import FILE` | Save the session bundle `/session export` wrote on another console (or this one) in this store, bound to `--root`, and resume it; refused when the session is saved here already (resume it with `--session`) and when combined with `--session`, `--continue`, `--repair` or `--improve`. Its MADE instance continues in a successor and the handoff is recorded in KMP under `ws:<id>` |

| Variable | Effect |
|:--|:--|
| `OPENROUTER_API_KEY` | The OpenRouter key, for models and for Jev under `jev.provider` `openrouter` (the default). Wins over [`credentials.json`](#credentialsjson). Never passed to plugins or local commands; redacted from diagnostics |
| each `local_models[].api_key_env` | A local server's key; treated like `OPENROUTER_API_KEY` |
| `TYPESAFE_API_KEY` | Jev's key under `jev.provider` `typesafe`; without it that Jev stays off. Redacted when Jev uses it, but still available to plugins: KMP reads it for its own Jev features |
| `AXLR_LANG` | Interface language; between `--lang` and `language` |
| `NO_COLOR` (non-empty), `TERM=dumb` | Monochrome output; `TERM=dumb` also leaves the terminal title alone. No settings equivalent |
| `XDG_CONFIG_HOME`, `XDG_STATE_HOME`, `XDG_DATA_HOME`, `XDG_RUNTIME_DIR`, `HOME` | [Where the files live](#where-the-files-live) |

Local commands (`local_exec`, checks, forged tools) receive only an absolute `PATH` and `HOME`, whatever the shell exports: the absolute folders of the inherited `PATH`, or `/usr/local/bin:/usr/bin:/bin` when it names none. On Windows the system folders the `PATH` lacks are added, and `SystemRoot` and `USERPROFILE` go along. The HTTP service gives its commands the same environment ([service configuration](api.md#the-consoles-loop-in-the-service)). MCP servers receive only what [`env` and `env_from`](#env-and-env_from) give them.

## credentials.json

`<config>/credentials.json`, beside `settings.json`, holds the OpenRouter key the setup assistant saved for a person who does not export `OPENROUTER_API_KEY`. Source: [credentials.go](../tui/adapters/storage/credentials.go).

```json
{
  "openrouter_api_key": "sk-or-v1-…"
}
```

| Key | Type | Meaning |
|:--|:--|:--|
| `openrouter_api_key` | string | The key: non-empty, at most 512 bytes, no spaces or control characters anywhere. Models and, under `jev.provider` `openrouter`, Jev use it |
| `typesafe_api_key` | string | Jev's key under `jev.provider` `typesafe`, the setup assistant's answer when no OpenRouter key exists; same format |

- **Precedence.** When `OPENROUTER_API_KEY` is set and non-empty, the file's OpenRouter key is not used. Otherwise its key is used as if the variable held it. `TYPESAFE_API_KEY` wins over `typesafe_api_key` the same way.
- **Privacy.** A regular file, not a link, with no permission bits for group or others (`0600` or `0400`). Otherwise the launch stops: `<path> holds a key and must be a regular file readable only by you; run chmod 600 <path>`. The key is redacted from the app log and diagnostics like the variable, and it is never given to plugins, local commands or the model: plugins receive only their explicit environment, and this key is not an environment variable.
- **Format.** At most 16 KiB (`credentials.json exceeds 16 KiB`); one JSON object with no other key and nothing after it (`invalid credentials.json JSON`); a malformed key gives `credentials.json has an invalid openrouter_api_key`. A missing file means no saved key.
- **Writes.** Only the setup assistant writes it: atomically, through a `.axlr-credentials-*` temporary file of mode `0600`, synced and renamed, the directory created `0700`. Delete the file, or the key in it, to forget the key; exporting `OPENROUTER_API_KEY` overrides it without deleting it.

### The setup assistant

On the first launch in an interactive terminal, when `settings.json` does not exist yet, no legacy `model-preference.json` names a model, and neither `--model`, `--session`, `-c`, `--repair` nor `--improve` was given, the console runs a short assistant before opening; `axlr-tui setup` runs it again on demand. It asks for the language, the OpenRouter key or a local server (it probes the usual loopback ports of llama.cpp, vLLM, Ollama and LM Studio) and the model, then about Jev, and can install KMP and MADE. Jev: with an OpenRouter key and no `jev` section yet, it asks whether to turn Jev on through that key (one yes/no question, default no), since the key is there for the models and Jev sends session content to a second service at a cost; a setup without a terminal leaves Jev off. Without an OpenRouter key, a TypeSafe key it finds turns Jev on with `provider` `typesafe`, or it asks for one (Enter skips). It writes `language` as soon as it is chosen, so `settings.json` exists from then on and a later launch does not ask again; then `model` and a `local_models` entry, the key to `credentials.json` (only a key it typed and OpenRouter accepted, never one from the environment), and the engines' entries to [`mcp.json`](#mcpjson). Its source is [setup.go](../tui/cmd/axlr-tui/setup.go); [getting started](getting-started.md#2-start-a-console) walks through it.

## mcp.json

`mcp.json` lists the MCP servers the console connects at startup and the approval policy of each. Path: `<config>/mcp.json`, or the absolute path given with `--mcp-config` (which must exist; the default may be missing, meaning no persistent servers). Sources: [mcp_config.go](../tui/adapters/storage/mcp_config.go), [mcp_config_store.go](../tui/adapters/storage/mcp_config_store.go), [mcp_plugin_config.go](../tui/dto/mcp_plugin_config.go). [Plugins](plugins.md) explains how servers are added from the console.

### File requirements

Stricter than `settings.json`:

- Opened without following links; a regular file with no permission bits for group or others, at most 64 KiB. Each failure names the file and the fix: `MCP config <path> has mode 0664 and must not be readable or writable by other accounts; run chmod 600 <path>` (the case of a file copied under umask 002 on 10 October 2026), `… is not a regular file; replace it with a regular file of mode 0600`, `… is <n> bytes; the limit is 65536 bytes (64 KiB)`.
- Valid UTF-8 (`invalid MCP config size or UTF-8`); one JSON object with **no unknown field** at any level and nothing after it (`invalid MCP config JSON`).
- `version` must be `1`, and `plugins` may hold at most 32 entries (`invalid MCP config version or plugin count`).
- Each entry's manifest must load, and no two entries may resolve to the same manifest `id` (`duplicate MCP plugin ID`).

Writes (`/mcp` approval changes, URL installs, `/plugin` packages, `/update`, `P` on MADE) take an exclusive lock on `mcp.json.lock` (`0600`, private, like the settings lock), re-read the file, and replace it atomically through a `.axlr-mcp-*` temporary file of mode `0600`. The console rewrites the whole file, two-space indented.

### Top level

```json
{
  "version": 1,
  "plugins": [ ]
}
```

| Key | Type | Meaning |
|:--|:--|:--|
| `version` | integer | Must be `1` |
| `plugins` | array | At most 32 [entries](#plugin-entries); `null` or `[]` means none |

### Plugin entries

| Key | Type | Default | Meaning |
|:--|:--|:--|:--|
| `manifest` | string | required | Absolute path of an [MCP manifest](#mcp-manifests). The registration id is the manifest's `id`, not anything in this entry |
| `name` | string | the manifest `id` | Display name in `/mcp`; valid UTF-8 without NUL |
| `description` | string | `""` | Shown in `/mcp`; valid UTF-8 without NUL |
| `purpose` | `"tools"` \| `"memory"` \| `"ceremony"` | `"tools"` | The capability the server contributes, shown in `/mcp` (`invalid plugin purpose`). What the console drives depends on the [id](#the-kmp-and-made-ids), not on this field |
| `approval` | `"manual"` \| `"auto"` | `"manual"` | `manual` asks for every call of this server's tools; `auto` runs its allowed tools without a card, future tools included when the manifest allows `*`. Changed from `/mcp` (`A` or Enter, then confirm) (`invalid plugin approval mode`) |
| `env` | object of string → string | `{}` | Literal environment values for the server process |
| `env_from` | object of string → string | `{}` | Environment variables copied from AXLR's own environment: key is the name in the child, value the host variable's name |

`env` and `env_from` together hold at most 64 entries (`too many MCP plugin environment entries`).

### env and env_from

For a stdio server, `env` and `env_from` form the **complete** environment of the child process. Nothing is inherited: an entry with neither map starts the server with an empty environment, without even `PATH` or `HOME`. Add `"env_from": {"HOME": "HOME", "PATH": "PATH"}` when the server needs them, as most launchers do.

- Names, in both maps and as `env_from` sources, must match `^[A-Za-z_][A-Za-z0-9_]*$`; an `env` value must not contain NUL. Otherwise `invalid MCP plugin environment` or `invalid MCP plugin environment source`.
- A name may not appear in both maps (`duplicate MCP plugin environment key`).
- `env_from` is resolved at launch. A host variable that is not set gives the child an **empty** value, not an error.
- `OPENROUTER_API_KEY` is refused as an `env` name and as an `env_from` name or source. Every local model's `api_key_env` is refused as an `env_from` source: the launch stops with `model key <VAR> cannot be passed to plugins`. `TYPESAFE_API_KEY` is allowed.
- A Streamable HTTP server (a manifest with `url`) accepts no environment at all: any `env` or `env_from` entry fails its registration (`invalid MCP URL registration`).
- `P` on MADE persists `MADE_AUTH_TRUSTED_HOST_ID` as a literal `env` value. It does not replace a key that `env_from` resolves: when that host variable is unset, the work grant is issued all the same and each launch pins the work identity instead (until 21 November 2026 the refusal, `MCP environment key is resolved from the host environment`, failed the preparation at every launch).

Prefer `env_from` for secrets, so the value stays in your secret manager rather than in the file. The app log redacts the values of plugin variables whose names look secret (`KEY`, `TOKEN`, `SECRET`, `PASS`, `AUTH`, `CREDENTIAL`, `COOKIE`).

### The kmp and made ids

Two registration ids, taken from the manifest's `id`, change what the console does:

| id | Turns on |
|:--|:--|
| `kmp` | `axlr_remember`, ceremony memory, the KMP guide root and the memory reminder; see the [KMP runbook](runbooks/kmp.md) |
| `made` | The driven ceremonies (`/debug`, `/delivery`, `/incident`, `/repair`, `/improve`), `/plan` with MADE plans, self-repair, `/jobs`, and `P` in `/mcp`; see the [MADE runbook](runbooks/made.md) |

Package-generated registrations are usually named `<package>-<server>` and do not count. `/update` considers only the entries whose manifest id is `kmp` or `made`, and updates one only when its manifest has a `command` and no `args`; a URL engine or a custom argument list is left to its owner. An update writes a new manifest to `<dir of mcp.json>/engines/<id>-<random>.json` pointing at the new launcher, keeps the original `allow_tools`, and switches only that entry's `manifest`; its name, purpose, approval and environment are kept. `/update` and the setup assistant also install an official package that `mcp.json` lacks: they prepare its store, write `<dir of mcp.json>/engines/<id>-<random>.json` and append the entries below; an existing registration is never replaced.

### Full examples

The KMP entry the installer writes (`purpose` `memory`, the embedded backend pinned, `HOME` and `PATH` passed through; no store, which the console chooses per workspace at launch and pins into the child environment itself). Its `approval` is `auto` from `/update` and from the assistant unless you answer no to recording memories without a card, which gives `manual`:

```json
{
  "manifest": "/home/you/.config/axlr/engines/kmp-1234567890.json",
  "name": "KMP",
  "description": "Underpass graph-temporal agent memory",
  "purpose": "memory",
  "approval": "auto",
  "env": {"KMP_MCP_BACKEND": "embedded"},
  "env_from": {"HOME": "HOME", "PATH": "PATH"}
}
```

An entry written before 13 October 2026 also carries `"KMP_MCP_DATA_DIR": "/home/you/.local/share/kmp/default"`; the console treats that value as the old pin and still opens a checkout's `.kernel`. Any other directory in `KMP_MCP_DATA_DIR` is yours and wins.

A MADE entry for the installed embedded launcher, which finds its private store configuration through `HOME`:

```json
{
  "manifest": "/home/you/.config/axlr/engines/made-0987654321.json",
  "name": "MADE",
  "description": "Underpass agentic ceremonies, structured reviews and human approval procedures",
  "purpose": "ceremony",
  "approval": "manual",
  "env_from": {"HOME": "HOME", "PATH": "PATH"}
}
```

After `P`, the MADE entry gains `"env": {"MADE_AUTH_TRUSTED_HOST_ID": "axlr-work-…"}`. A `MADE_AUTH_TRUSTED_HOST_ID` that is no AXLR work identity (not `axlr-work-…` or `…-axlr-work`, such as the embedded launcher's own `made-local-host-…`) is the operator's to grant: `P` cannot, the launch line and `P` say to remove the variable (the next launch derives and grants a work identity) or set a work identity, `/mcp` shows no grant for it, and the header says `MADE not prepared: see /mcp` instead of promising an instance at the first prompt (until 30 November 2026 it showed `axlr-default-work-v3-e3b0c442`, the digest of an empty identity, and the launch line said to press `P`). A directly managed `made-mcp` needs its store, policy, identity and cursor key spelled out; the [MADE runbook](runbooks/made.md#direct-binary-or-remote-operator-setup) has that entry. A complete file with both engines and a third-party server:

```json
{
  "version": 1,
  "plugins": [
    {
      "manifest": "/home/you/.config/axlr/kmp.json",
      "name": "KMP",
      "purpose": "memory",
      "approval": "manual",
      "env": {"KMP_MCP_BACKEND": "embedded", "KMP_MCP_DATA_DIR": "/home/you/memory/axlr"},
      "env_from": {"HOME": "HOME", "PATH": "PATH"}
    },
    {
      "manifest": "/home/you/.config/axlr/made.json",
      "name": "MADE",
      "purpose": "ceremony",
      "approval": "manual",
      "env_from": {"HOME": "HOME", "PATH": "PATH"}
    },
    {
      "manifest": "/home/you/.config/axlr/plugins/notes.json",
      "name": "Notes",
      "description": "Team notes over HTTP",
      "purpose": "tools",
      "approval": "manual"
    }
  ]
}
```

## MCP manifests

An MCP manifest describes how to reach one server and which of its tools AXLR may call. `mcp.json` entries and `--plugin` point at manifests by absolute path. Source: [manifest.go](../plugins/manifest.go), [registration.go](../plugins/registration.go).

```json
{
  "manifest_version": 1,
  "id": "kmp",
  "command": "/home/you/.local/bin/kmp-mcp",
  "args": [],
  "allow_tools": ["*"]
}
```

| Key | Type | Required | Meaning |
|:--|:--|:--|:--|
| `manifest_version` | integer | yes | Must be `1` (`unsupported plugin manifest version`) |
| `id` | string | yes | The registration id: `^[A-Za-z][A-Za-z0-9_-]*$`. `kmp` and `made` are [special](#the-kmp-and-made-ids) |
| `command` | string | one of `command`, `url` | Absolute path of a stdio server's executable. No `PATH` lookup, no shell |
| `args` | array of strings | with `command` | The arguments, each a JSON string without NUL. Required when `command` is set, even if empty (`plugin args must be an array`) |
| `url` | string | one of `command`, `url` | A Streamable HTTP endpoint: absolute `http` or `https`, with a host, no user info and no fragment (a query is allowed). No `args` and no environment with it (`invalid MCP URL`) |
| `allow_tools` | array of strings | yes | The tools AXLR may call: `["*"]` for every tool the server advertises, or a list of distinct tool names (`^[A-Za-z0-9_.-]+$`, up to 128 characters). Empty is refused |

Exactly one of `command` and `url` (`plugin requires one MCP transport and nonempty allow_tools`). Any other key is refused (`unknown plugin manifest field "…"`), as is a key given twice, trailing JSON, or a file over 64 KiB or not UTF-8. There is no `limits` key or any other: timeouts and output limits are AXLR's own. The manifest's mode is not checked, but keep it private like the files that point to it.

The manifests AXLR writes itself: `engines/<id>-<random>.json` by `/update` (stdio, `"args": []`), and `plugins/<id>.json` by `/mcp` when you add a server by URL, created exclusively with mode `0600` and `"allow_tools": ["*"]`.

## Complete settings.json example

Every key with a value. The file passes validation as written; to launch with it, also export `TEAM_LLM_KEY` for the third local model, or drop that entry. Nothing is required; a real file usually holds a handful of these.

```json
{
  "model": "z-ai/glm-5.3-flash",
  "favorite_models": ["z-ai/glm-5.3-flash", "anthropic/claude-haiku-5.5", "local/qwen3.8-27b"],
  "reviewer_model": "anthropic/claude-haiku-5.5",
  "language": "es",
  "theme": "auto",
  "icons": "safe",
  "reduce_motion": false,
  "notify": "bell",
  "approvals": {
    "autonomous": false,
    "allowed": [
      {"Kind": "local", "LocalOperation": "read", "Plugin": {"PluginID": "", "ToolName": ""}},
      {"Kind": "plugin", "LocalOperation": "", "Plugin": {"PluginID": "kmp", "ToolName": "kmp_ask"}}
    ]
  },
  "context_tokens": 131072,
  "prompt_tokens": 64000,
  "turn_tool_calls": 32,
  "max_session_usd": 5,
  "local_models": [
    {
      "id": "local/qwen3.8-27b",
      "name": "Qwen3.8-27B (llama.cpp)",
      "url": "http://127.0.0.1:8080/v1",
      "context_tokens": 65536,
      "tools": true,
      "stream_idle_seconds": 600,
      "stream_max_minutes": 60
    },
    {
      "id": "local/gemma-4-31b",
      "name": "Gemma 4 31B (vLLM)",
      "url": "http://127.0.0.1:8082/v1",
      "model": "gemma-4-31b",
      "context_tokens": 65536,
      "stream": false,
      "thinking": false
    },
    {
      "id": "local/team-server",
      "name": "Team GPU server",
      "url": "https://llm.example.com/v1",
      "model": "qwen3.8-27b",
      "api_key_env": "TEAM_LLM_KEY",
      "context_tokens": 131072
    }
  ],
  "models": {
    "z-ai/glm-5.3-flash": {
      "provider": {"sort": "throughput", "ignore": ["openinference"], "max_price": {"completion": 1}},
      "reasoning": {"effort": "low", "exclude": true},
      "max_tokens": 8192
    },
    "anthropic/claude-haiku-5.5": {
      "provider": {"data_collection": "deny", "zdr": true},
      "reasoning": {"max_tokens": 2048}
    }
  },
  "exec_sandbox": {
    "mode": "auto",
    "network": true,
    "writable": ["/home/you/.cache/go-build", "/home/you/go/pkg/mod"]
  },
  "forged_tools": true,
  "catalogs": [
    {"name": "acme", "url": "https://tools.intranet.acme/index.json", "public_key": "RWRhY21lZG9jc7JU8iG+4Xf85Q3Rspj1ARuikOVIzFzTP10NHeP42at5"}
  ],
  "engines": {"shared": true},
  "ceremonies": {"profile": "auto"},
  "plan": {"model": "session", "auto_approve": false},
  "repair": {
    "repository": "underpass-ai/AXLR",
    "directory": "/home/you/repairs",
    "auto_merge": false,
    "watch_minutes": 45,
    "about": "project:AXLR",
    "autonomous": true,
    "max_attempts": 2,
    "install": false
  },
  "jobs": {"max_active": 2},
  "jev": {"tool": false, "final_check": false, "final_threshold": 0.5, "provider": "openrouter", "model": "jev-1.14", "timeout_ms": 20000},
  "trace_retention_days": 30,
  "trace_payloads": false
}
```

Notes on the example:

- **Model and appearance.** The default model is GLM 5.3 Flash on OpenRouter; the two favorites and a local model are listed first in `/model`. Postmortems are reviewed by Claude Haiku 5.5. Spanish labels, automatic theme, safe icons, animations on, the bell when a long turn ends.
- **Approvals.** Manual approval, except reads (which never need a card anyway) and KMP's `kmp_ask`, which were always-allowed from their cards.
- **Context.** `context_tokens` 131,072 caps every model's window; the two loopback models keep their own 65,536. `prompt_tokens` and `turn_tool_calls` repeat their defaults. A session stops sending requests at $5.
- **Local models.** llama.cpp on port 8080 with the stream defaults written out; vLLM on 8082 with its served model name, whole replies and thinking off; a remote team server over `https`, whose key the launch reads from `TEAM_LLM_KEY` and stops if it is unset. None of them appears under `models`, which would be refused.
- **models.** GLM is routed by throughput, away from OpenInference and from any endpoint charging more than $1 per million output tokens, with low reasoning effort hidden from the reply and completions capped at 8,192 tokens. Haiku is restricted to endpoints that neither collect data nor retain it, with a 2,048-token reasoning budget (a budget, so no `effort`).
- **Safety and engines.** Commands are confined where bubblewrap works, with Go's caches writable and the network kept. Forged tools are on. Consoles share one KMP and one MADE process.
- **Ceremonies.** Compact profile for small windows (with the 131,072 cap, remote sessions stay standard), plans decomposed by the session's model and approved by you, repairs of AXLR itself in `/home/you/repairs` with every default spelled out, two jobs at once.
- **Jev and diagnostics.** Jev is off, so it sends nothing; its other values are the defaults, OpenRouter with `jev-1.14`. Traces older than 30 days are pruned and request bodies are not captured.
