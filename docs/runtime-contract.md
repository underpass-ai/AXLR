# The runtime contract

What a program needs from AXLR to run one unit of work and read what came of it, without a screen and without reading traces. It is the contract between the control plane of Underpass Bots, which decides *when, where, as whom and under which permissions* a unit of work runs, and AXLR, which decides *how* an agent reasons and uses tools (the [master plan](plans/2026-10-23-master-plan.md), Phase 0). Two surfaces speak it, with the same words: the one command `axlr-tui --exec` and the service `axlr-serve`.

## One execution is one session

An execution is a session of AXLR: its transcript, its tool calls with their decisions, its usage ledger and its MADE instance, as the [console](console.md) keeps them. The session stays after the execution ends, so a later execution can continue it (a decision on a pending call, a new prompt). Past the context cap the execution goes on in a successor session; the result names every session it spanned.

| Concept | In AXLR |
|---|---|
| Execution | A session, plus the successors its context cap opened |
| Request | A prompt (or a decision) for a session, with its model, workspace, work mode and approval level |
| Result | The object below, written once when the execution ends |
| Events | The turn's steps as they happen (JSON lines, or the service's journal) |

## Request

| Input | `axlr-tui` | `axlr-serve` |
|---|---|---|
| Prompt | `--exec "<prompt>"` | `StartTurn` (`prompt`) |
| Model | `--model`, or `settings.json`, or the session's; with a routing, its first candidate when none is given | `CreateSession` (`model`, which a routing may leave out) |
| Workspace | `--root` (the current directory by default) | The service's `workspace` |
| Work mode | `--mode normal\|review\|writer\|research` | None: normal |
| Approval level | `--approve none\|local\|all` | None: every call waits for an `approver` |
| Session to continue | `--session <id>` | `session_id` |
| Decision on a pending call | `--session <id> --decide approve\|deny [--call <id>]` | `DecideSessionTool` |
| Policy | `--policy <file.json>` (with `--exec` or `--decide`) | `CreateSession` (`policy`) |
| Budget | `--budget <file.json>` (with `--exec` or `--decide`) | `CreateSession` (`budget`) |
| Sandbox | `--sandbox <file.json>` (with `--exec` or `--decide`) | `CreateSession` (`sandbox`) |
| Routing | `--routing <file.json>` (with `--exec` or `--decide`), else `settings.json`'s `routing` | `CreateSession` (`routing`), else the service's `settings.json` `routing` |
| Skills | `--skills <file.json>` (with `--exec` or `--decide`) | `CreateSession` (`skills`) |
| Correlation | `--correlation <file.json>` (with `--exec` or `--decide`) | `CreateSession` (`correlation`) |
| Messages while it works | `--steer-file <file>` (with `--exec` or `--decide`) | — |
| Memory store | `--kmp-store <dir>`: the KMP store the session opens, an absolute directory, over `mcp.json`'s pin and the workspace's checkout | — |

The memory store is the program's to give. Without `--kmp-store` the console resolves it as for a person (the checkout's `.kernel`, else the operator's pin or the per-user default), and every bot a node runs on one host would share the operator's own store: on 8 November 2026, 1 093 bot sessions had landed in it. A program that runs executions for many bots gives each one its own directory, `--kmp-store <state>/kmp/<bot>`, on every `--exec` and every `--decide` of that bot, so the decision's turn opens the store the execution wrote; the startup line says `KMP store <dir> (given by --kmp-store)`. The store is created when missing, as the console prepares any store it chooses.

A program that runs a team of bots gives the team's members one store, `--kmp-store <state>/kmp/<team>`, and says so in each member's policy with `memory.team` ([Policy per execution](#policy-per-execution)): the flag chooses the directory, the policy says whose it is and what the member may write in it. KMP's store takes several processes at once (SQLite in WAL mode; a second writer waits for the first), so members that run at the same time share it as it is.

The approval level is the run's own policy on top of `settings.json`: `none` approves nothing the settings do not, `local` the workspace's reads, writes and commands and the forged tools, `all` every tool. The destructive list (`approvals.always_ask`) asks either way, and a call it holds ends the execution in `needs_decision`. A policy decides outside the model: the model asks, the policy answers.

## Messages while it works

A person can write to an execution while it runs, as the console's queued prompt: `axlr-tui --exec --steer-file <file>` (and `--decide --steer-file`) reads the file between model steps and gives the model what is new, with a note that the person wrote it while the run worked. One message per line, plain text or `{"text": "..."}`; a line counts once it ends in a newline, so a writer appends it in pieces, and the file need not exist when the run starts. A message written after the run's last step gets one more turn before the execution ends; one written after the result line is not read. Each message taken writes a `steered` line, and the model's words come as `text` lines as before. A line longer than 64 KiB is skipped.

## Policy per execution

A program narrows what an execution may do with tools, under the approval level and the settings: `axlr-tui --exec --policy <file.json>` reads it (and `--decide --policy`, for a decision under it), `CreateSession` takes it as `policy` and `GetSession` shows it. The session keeps it, so every later turn and decision applies it. The file holds the object below, with or without the `policy` wrapper; an unknown field refuses it, as the service refuses unknown fields. Every file of an execution (`--policy`, `--budget`, `--sandbox`, `--routing`, `--skills`, `--correlation`) and every `CreateSession` body names its fields exactly as this page spells them, at every level and each once: `"Profile"`, `"Tools"` or a second `"profile"` refuses it, and so do `null` and `{"budget": null}`, which are no object. Until 30 November 2026 a field was matched without case and the last of two won, so `"Profile":"none"` after `"profile":"process"` ran the commands unconfined, `"Tools":{"Deny":[]}` emptied the deny list, and a null budget ran without limits.

```json
{"policy": {"level": "observe", "tools": {"allow": [{"name": "observability.query_logs"}, {"name": "local_read", "arguments": {"path": "logs/**"}}], "deny": [{"name": "local_exec"}]}, "memory": {"team": "qa"}}}
```

| Field | Meaning |
|---|---|
| `level` | The execution's autonomy (below) |
| `tools.allow` | The tools the execution may use. With an allow list, every tool it does not name is forbidden; without one, the level alone decides |
| `tools.deny` | The tools it may not use; a deny rule wins over an allow rule |
| A rule's `name` | The tool's name as the model calls it (`local_read`, `axlr_recall`); an MCP tool also by its own name or `<plugin>/<tool>`, since a name the model cannot use (a dot in it, a collision) is aliased. `*` matches within a name or a path segment, `**` across segments, `?` one character: `local_*`, `observability/*` |
| A rule's `arguments` | Patterns the call's arguments must match, each over the argument's value as text (a string as it is, anything else as its JSON). A rule with patterns matches only a call that carries every named argument with a matching value: `{"name": "local_exec", "arguments": {"program": "kubectl", "args": "*get*"}}`. A deny rule also matches every other spelling of what the argument names, for the arguments AXLR resolves itself: the `path` of `local_read`, `local_write`, `local_edit`, `local_search`, `local_list` and `axlr_deliver`, and the `cwd` of `local_exec`, clean and slash separated (`./src/x`, `src/./x` and `src//x` are `src/x`; an empty scope is `.`; an absolute `cwd` by each of its tails, since the policy does not know where the workspace begins), its pattern read without a leading `./` too (`./src/**` is `src/**`) and otherwise as written, so a rule that refuses a spelling (`**/./**`, `**//**`) keeps refusing that spelling alone; and the `program` of `local_exec` by its base name (`/usr/bin/git` and `git.exe` are `git`) and, behind `sudo`, `doas`, `env`, `nice`, `time` or `nohup`, as the program the wrapper runs, with that program's `args`; and a command line sent as the program (`"git status --short"`, which a tolerant session splits before running it) as the command it runs. An allow rule matches the text as it is, so no spelling widens it. Until 30 November 2026 a deny rule matched the text alone, and `./src/x.py` was written under a deny on `src/**`. Neither reads inside a shell's `-c` string (deny `sh` and `bash` too where that matters), follows a symlink in the workspace, or knows that a `local_search` or `local_list` of `.` reaches files under a denied `docs/**`: name the tools whose scope you deny |
| `memory.team` | The team the execution shares its memory with; absent, its memory is its own alone. A name of at most 64 characters with no whitespace, control character, `.`, `:`, `/` or `\` |
| `local_exec.require_prefix` | Programs a command may run only right behind a wrapper: `{"program": "cargo", "prefix": ["flock", "/path/to/lock"]}` lets cargo run only as `flock /path/to/lock cargo …`. Absent, the policy says nothing of the commands' form. One rule per program, 1 to 32 rules; [below](#a-program-only-behind-a-wrapper) |

| `level` | What it allows |
|---|---|
| `observe` | Reads only: `local_read`, `local_search`, `local_list`, the read-only host tools (`axlr_tools`, `axlr_history`, `axlr_skill`, `axlr_session`, `axlr_logs`, `axlr_catalog`, `axlr_repair_status`, `axlr_recall`, `axlr_judge`) and the MCP tools the allow list names. MCP does not say which of a server's tools read, so the allow list vouches for the ones it names; `tui/domain/tool_reads.go` is the one list of reads |
| `propose` | Observe, and `local_write` or `local_edit` of a plan or a diff: a document (`.md`, `.mdx`, `.txt`, `.rst`, a file under `docs/`) or a `.diff` or `.patch` file |
| `act-with-approval` | The allowed writes and MCP tools, each with a decision, whatever the run's approval level allows |
| `act-within-policy` | The allowed writes and MCP tools, without a decision of the policy's own |

What the policy decides, and what it leaves to the rest of the chain:

- A call the policy forbids is refused outside the model, before any card: the model reads `forbidden by the execution's policy: <reason>` as the tool result, the call is `forbidden` in the result's `tool_calls`, and the execution goes on to its answer. A tool the policy forbids by name is not offered to the model at all: neither in its tool list nor by `axlr_tools`; `axlr_call_tool` stays while an MCP tool is allowed, and resolves to the MCP tool the policy judges. `axlr_correct_call` stays while a write, an edit or a command is allowed, unless a rule denies it by name, and becomes the call it [corrects](console.md#correcting-a-refused-call), which the policy judges.
- The policy only narrows. A call it allows still passes the run's approval level (`--approve`), the settings' rules, the work mode and the destructive list, which keep the last word: under `--approve none` an allowed write still waits for a decision (`needs_decision`), and `git push --force` asks under every level. `act-with-approval` adds a card even under `--approve all`.
- The execution's memory is bound by the policy as its tools are. `axlr_remember` writes the execution's own memory, not the system it observes, so every level allows it under the allow list: an `observe` bot keeps what it learned for its next task. `axlr_remember` and `axlr_recall` take only the session's own abouts (the workspace's project about and its `ws:` about; an about selected with `axlr_session` does not move the boundary, and a write that names none lands in the workspace's); another bot's about or the person's `user:<login>` is refused as another's. In such a session the request's `axlr_remember` schema bounds `about` to those abouts, an enum with the default first and a description that says to leave it out, and a refusal starts with which about to use: Codex models fill every field of a schema, and on 12 November 2026 they invented an about meaning "none" (`project:dev.void`, `project:dev.ready-unused`). A blank `about` or `continuation` is one left out. The recall note at the first prompt wakes the project about and the `ws:` about of the workspace's previous session (a node gives each bot one workspace, so that is the bot's previous task), never the person's about; and what Jev settles as a preference or feedback stays in the execution's about.
- A policy with `memory.team` shares the execution's memory with that team (10 November 2026: with a store per bot, `qa-jefe` never read what `qa-explorador` recorded). The store the program gave is the team's, and nobody else's memory is in it, so the execution reads every about of it, with `axlr_recall` and with KMP's own verbs. It writes three: its own, `project:<team>.<workspace name>`, where a write that names no about lands; the team's, `project:<team>`; and its `ws:` about. A teammate's about is refused for writing, by `axlr_remember` and by `kmp_write_memory` called through `axlr_call_tool` alike (a write with no about is refused too, and a continuation commits a write already judged), so a memory is always its author's. KMP takes no path separator in an about, which is why the member follows a dot. The recall note wakes the member's about and the team's; `axlr_session` shows the second as `team_about`. Each member registers its own agent in the store (the install's key followed by the workspace's name), so the store says which bot wrote what. Only `kmp_write_memory` is held to the boundary: a policy that allow-lists another KMP verb that writes (`kmp_ingest`, `kmp_relabel`, `kmp_curate`, `kmp_condense`) vouches for it as for any MCP tool.
- A decision taken under the policy cannot run what it forbids: `--decide approve` (or `DecideSessionTool`) on a forbidden call refuses it.
- The skill index and its rule to call `axlr_skill` first reach the system prompt only when the execution is offered `axlr_skill`.

### A program only behind a wrapper

A program that shares a resource between agents can require a wrapper before one program: with `local_exec.require_prefix`, every `local_exec` call that runs the program must run it right behind the prefix's words, under every level (added on 19 December 2026, issue #317: told in the prompt to run cargo only as `flock <lock> cargo …`, a local model ran it without the wrapper 6 times in 52 commands, and a deny rule could not say "only behind this").

```json
{"policy": {"level": "act-within-policy", "tools": {}, "local_exec": {"require_prefix": [{"program": "cargo", "prefix": ["flock", "/tmp/build.lock"]}]}}}
```

| Rule | What it means |
|---|---|
| `program` | A bare name of letters, digits and `. _ + -`, matched by base name and without case: `/usr/bin/cargo`, `./cargo`, `cargo.exe` and `CARGO` are cargo |
| `prefix` | 1 to 16 words, matched exactly once quotes are taken off, right before the program: `flock /tmp/build.lock cargo test` and `bash -c "cd x && flock '/tmp/build.lock' cargo test"` run; `flock -n /tmp/build.lock cargo`, `/usr/bin/flock /tmp/build.lock cargo` and `flock /tmp/build.lock -c 'cargo t'` do not, since the policy says how the wrapper is written. A word may not name the program |

How a command is read:

- Every word of the command is held to the rule, not only its program: `cargo t`, `env cargo t`, `nice -n 5 cargo t`, `timeout 60 cargo t`, `xargs cargo t`, `sudo cargo t` and `strace cargo t` are refused, and so is `grep -rn cargo .`, whose word may be a program for all the policy knows (the refusal points to `local_search`, which finds the text). Wrappers, their options and numbers before the form are fine: `timeout 600 flock /tmp/build.lock cargo t`, `env FOO=1 nice -n 5 flock /tmp/build.lock cargo t`. Once the program runs in the required form as the command, the words after it are its own arguments; the form elsewhere in a command does not cover a bare program after it (`find . -exec flock /tmp/build.lock cargo b \; -exec cargo t \;` is refused), nor another rule's program (`flock /l2 npm exec -- cargo t`).
- A shell's string is read as the shell reads it, command by command: the `-c` string of `sh`, `bash`, `dash`, `zsh`, `ksh` and the like wherever it stands and past any options (`bash -lc`, `bash -euo pipefail -c`, `env A=1 bash -c`, `find -exec bash -c`), nested strings, a shell's script on `stdin` (`-s`, no operand, `/dev/stdin`), and the strings of `flock -c`, `su -c` and `su -lc`, `runuser -c`, `script -c` and `script -qc`, `env -S` and `env -iS`, and `watch`. Quotes and backslashes come off first (`c\argo`, `ca''rgo` and `"car"go` are cargo), and the string splits at `;`, `&&`, `||`, `|`, `&`, newlines and parentheses, so `sh -c "flock /tmp/build.lock cargo b; cargo t"` is refused for its second command. A carriage return is part of a word, as sh reads it, and zsh's `=cargo` is cargo.
- What the console cannot read with confidence, it refuses while the policy has a rule, whatever the string runs: command substitution (`$( )`, backquotes), process substitution, here-docs and here-strings, `$'…'`, unbalanced quotes, a function definition, `eval`, `exec`, `source`, `.`, `alias`, `trap` and `enable`, a variable, a pattern or a brace expansion as the program or after a wrapper (`$X t`, `/usr/bin/car?o`, `{car,x}go`, `timeout 60 $C`), a pattern elsewhere that may name the program, a shell that reads its script from a pipe (`echo "cargo t" | sh`) or takes its `-c` string from one (`… | xargs sh -c`), an xargs whose program is its replace string (`xargs -I{} {} t`), a shell, runner or interpreter string built from the outer string's variable (`x='; cargo t'; sh -c "echo $x"`), and strings nested more than 8 deep. An interpreter whose code names the program is refused too: `python -c`, `perl -e`, `node -e`, `awk`, `sed`, `fish -c`, `pwsh`, `cmd /c` and the like.
- Not read: a script file (`bash build.sh`), a Makefile, a program's own configuration, a command a forged or catalog tool runs, and a wrapper the command shadows through `PATH`. A rule judges the command lines the model sends to `local_exec`.
- The refusal shows the required form, as `forbidden by the execution's policy: local_exec: cargo must run as: flock /tmp/build.lock cargo … (this command runs cargo without it: cargo test)`, and, unlike the policy's other refusals, tells the model to run the command again in that form and not to run the program through another tool. Since forged and catalog tools are not read, a policy that requires a wrapper should also deny `axlr_forge_tool` and `axlr_run_tool` where that matters.
- The session keeps the rules with the policy: `--session`, `--decide`, the successor sessions past the context cap and `GetSession` carry them, and the receipt's policy digest covers them.

## Budget per execution

A program bounds what an execution may spend, and AXLR enforces it outside the model: `axlr-tui --exec --budget <file.json>` reads it (and `--decide --budget`, for a decision under it), `CreateSession` takes it as `budget` and `GetSession` shows it. The file holds the object below, with or without the `budget` wrapper; an unknown field refuses it. Each limit is zero, or absent, for no limit.

```json
{"budget": {"seconds": 900, "requests": 20, "tool_calls": 60, "usd": 0.5}}
```

| Limit | What it counts | Where it is checked |
|---|---|---|
| `seconds` | The time since the execution began: when `--budget` was read, or `CreateSession` | A deadline on the turn's context: the model request or tool call in flight is cancelled at it |
| `requests` | The model requests the execution made, failed and cancelled ones included, the incident ceremony's fresh-context reviewer's too (until 30 November 2026 those were neither counted, itemized in the receipt nor routed) | Before each model request |
| `tool_calls` | The tool calls the execution ran: the ones approved, by a person or automatically. A call refused by the policy, the mode, the turn's call limit or a denial counts not | Before each call that would run |
| `usd` | The cost the execution's requests reported, summed; a request that reported none is not counted (`requests` less `cost_requests` in the result's usage), and the result's `warnings` say how many | Before each model request |

What the budget decides, and what it leaves as it is:

- A limit reached ends the execution with the status `budget_exceeded` and `error` naming the limit: `budget: tool_calls 60 reached`, `budget: usd 0.50 reached`. The request or call past the limit is never made. The session is left resumable with its pending state intact: a call the `tool_calls` limit refused stays pending (`pending` in the result), and `--decide approve` (or `DecideSessionTool`) under the same budget refuses it again; a run under a new `--budget` (or a session created without one) takes it. The model is told nothing: its next request is simply not made.
- The budget counts across the successor sessions a context cap opens: they are the same execution, so the successor carries the budget, its start and what was spent before it. The session keeps the budget, so a later turn of the same session counts under it too; a new `--budget` replaces it and counts from that moment, with the session's earlier requests, calls and cost left out.
- Once the execution has no request left, the console's own follow-up turns (the memory reminder, Jev's final check) are skipped, so a prompt that ended in an answer ends `completed`.
- The session's own cost cap (`max_session_usd`) and the turn's call limit (`turn_tool_calls`) in `settings.json` stay as they are; the budget only narrows further.
- Apart from the budget, `axlr-tui --exec` stops a model that repeats a failure: when the turn's last answers, `tool_failure_streak` of them in a row (`settings.json`, default 3), each had every call fail alike, the execution ends `failed` before its next request, with `error` `tool loop: <tool> failed <n> times in a row with the same error, so the run stopped: <the last failure>`. An answer counts once however many calls it has, so the count is how many times the model sent the failure after reading it. Alike means, for a refusal, the same text once the call's id and the values of its own arguments are taken out, so a model that sends a refused `axlr_remember` again with another invented `about` repeats the same failure; for a call that ran (a command that exited non-zero), the same arguments, `why` aside, and the same result without its request id and times, so different commands that fail the same silent way are not a loop. A call that worked, another failure, a call over the turn's budget or the person's next message ends the streak; a console note does not. The session is kept, its turn interrupted, for a person to read or resume. (On 12 November 2026 a bot on `codex/gpt-6.1-terra-high` sent a refused `axlr_remember` ten times until someone cancelled it by hand.) The console, where a person reads each failure, does not stop; `axlr-serve` and the repair and plan workers do not yet either.

## Sandbox per execution

A program chooses how an execution's commands are confined and what of the network they reach, and AXLR enforces it outside the model: `axlr-tui --exec --sandbox <file.json>` reads it (and `--decide --sandbox`), `CreateSession` takes it as `sandbox` and `GetSession` shows it. The file holds the object below, with or without the `sandbox` wrapper; an unknown field refuses it. It is a file of its own, as the policy and the budget are: there is no execution bundle.

```json
{"sandbox": {"profile": "process", "egress": "allowlist", "allow": ["api.github.com:443", "*.pypi.org"], "writable": ["/home/bot/.cache/go-build"], "readable": ["/home/bot/go/pkg/mod"]}}
```

```json
{"sandbox": {"profile": "container", "egress": "none", "container": {"image": "registry.example/tools:1.4", "runtime": "podman", "memory_mb": 2048, "cpus": 2, "pids": 512}}}
```

| Field | Meaning |
|---|---|
| `profile` | `none`, `process` or `container` (required) |
| `egress` | `none`, `allowlist` or `full`; absent is `none` for `process` and `container`, and `full`, the only one it takes, for `none` |
| `allow` | With `allowlist`, which needs at least one, at most 64: `host`, `host:port`, `*.domain` (its subdomains, not the domain itself), an IPv4 address or an `[IPv6]` address; no port allows 443 and 80 |
| `writable` | Absolute paths outside the workspace the commands may write, such as a build cache; at most 32, each existing, without commas |
| `readable` | Absolute paths under a hidden directory the commands may read, such as a module cache under the home; at most 32 |
| `container` | With `container`, which needs it: `image` (on the host already: AXLR never pulls), `runtime` (`podman` or `docker`; absent tries Podman, then Docker), and `memory_mb`, `cpus` and `pids`, each zero or absent for the runtime's default |

What each profile enforces:

| | `none` | `process` | `container` |
|---|---|---|---|
| Runs under | The console's own: unconfined, or the settings' [`exec_sandbox`](console.md#exec-sandbox) | bubblewrap | A rootless Podman, or Docker |
| Filesystem | The person's rights, or `exec_sandbox`'s | The system read-only; the workspace and `writable` read-write; `/home`, `/root`, `/run`, `/var/tmp`, `/mnt`, `/media`, `/srv` hidden behind empty filesystems, `$HOME` empty and writable and discarded with the command, `readable` read-only over them; a private `/tmp` | The image read-only; the workspace, `writable` and `readable` at their own paths; a private `/tmp`; nothing else of the host |
| Processes | The person's | PID, IPC, UTS, cgroup and user namespaces of their own, no nested user namespace, a session of their own, no new privileges, killed with the console | No capability, no new privileges, the console's uid and gid, the container removed when the command ends or is killed |
| Limits | The command's timeout and output limit | The same | The same, and `memory_mb`, `cpus`, `pids` |

What each egress enforces:

| `egress` | `process` | `container` |
|---|---|---|
| `none` | A network namespace with only a loopback: no route out, no name resolution, no host service | `--network none` |
| `allowlist` | The same, with one way out: AXLR's egress proxy | The same, through the same proxy |
| `full` | The host's network, and its resolver | The runtime's default network |

The allow list is enforced, not advisory. A command under `none` or `allowlist` has no network interface but its own loopback; under `allowlist` it starts through a relay, `axlr-tui` itself (or `axlr-serve`) bound read-only into the sandbox, which listens on `127.0.0.1:3128` inside it and passes each connection through a Unix socket to an HTTP proxy that AXLR runs outside it for that command. The command gets `HTTP_PROXY`, `HTTPS_PROXY` and `ALL_PROXY` (and their lower-case forms) pointing at the relay and an empty `NO_PROXY`, which curl, pip, npm, git and Go's HTTP clients read; a program that ignores them reaches nothing at all. The proxy tunnels `CONNECT host:port` and forwards plain `http://` requests, checking each destination, and each redirect, against the list; a refused one is answered `403`, and the command's stderr ends with `axlr sandbox: egress refused to <host:port> (not in the execution's allow list)`. What it cannot carry is refused by construction: UDP, name resolution from inside, and TCP from a client that cannot use an HTTP proxy (ssh, most database drivers). Its limits:

- AXLR resolves the names, outside the sandbox, with the host's resolver: a listed name whose DNS points into the host's own network reaches it there. An IP address in the list matches that address only.
- TLS goes end to end through the tunnel: the proxy sees the host and port, not the request, so a CDN that serves other sites behind a listed name is reachable through it.

What the sandbox does not cover:

- AXLR's own model requests (OpenRouter, a local model, a native API) are made by the AXLR process, outside the sandbox: the allow list neither governs them nor needs to name the model provider.
- MCP servers are AXLR's children (stdio) or endpoints AXLR calls, outside the sandbox too. The allow list is for what a command reaches itself: name an MCP server's host only when a command must call it.
- It confines `local_exec` and the forged tools, which `axlr_run_tool` runs through `local_exec`. The file tools (`local_read`, `local_write`, `local_edit`, search and list) are kept to the workspace by AXLR itself, sandbox or not.
- The `process` profile sets no memory or CPU limit and installs no seccomp filter: the command's timeout and output limit apply as to any command.

How it is chosen and refused:

- A sandbox this host cannot give ends the execution before its first request, never with a weaker one. AXLR runs one trivial command under bwrap, or asks the container runtime for the image, and checks the `writable` and `readable` paths: `--exec` exits 1 with `the execution's sandbox is unavailable here: …` (bwrap missing, user namespaces refused, the runtime or the image missing, a path missing), and `CreateSession` answers `422` with `sandbox_unavailable`. A sandbox the host loses during the execution refuses each command (`sandbox_unavailable` in its result) instead of running it unconfined.
- An execution's sandbox replaces the settings' `exec_sandbox` for its commands, with one floor: under `exec_sandbox.mode: required` its profile cannot be `none`, and under `exec_sandbox.network: false` its egress cannot be `full`.
- The session keeps the sandbox: later turns and `--decide` run under it without the flag, a new `--sandbox` replaces it, and the successor sessions a context cap opens carry it. `--exec` says on stderr what it got: `sandbox process (bwrap): …; egress allowlist (api.github.com:443)`, or `sandbox container (rootless podman, image …)`.
- A container on a rootful Docker daemon is confined as well, but the daemon runs as root: a flaw in it or in the kernel is a flaw as root. `--exec` says `rootful docker`; prefer a rootless Podman, or Docker in rootless mode.
- The `process` and `container` profiles need Linux; on macOS and Windows they are refused. Inside a container the relay is the AXLR binary itself, which runs there because AXLR's releases are static.

## Skills per execution

A program pins the catalog skills an execution reads, so a bot follows the procedure version it was given while a newer one is installed beside it: `axlr-tui --exec --skills <file.json>` reads them (and `--decide --skills`), `CreateSession` takes them as `skills` and `GetSession` shows them. The file holds the list below, with or without the `skills` wrapper; an unknown field refuses it. Catalog skills are installed beforehand, by a person (`/skills install`) or a program (`axlr-tui skills install … --yes`): an execution never installs ([catalog skills](console.md#catalog-skills)).

```json
{"skills": [{"name": "incident_triage", "version": "1.0.0", "catalog": "axlr"}]}
```

| Field | Meaning |
|---|---|
| `name`, `version` | The skill and the exact version (`major.minor.patch`) the execution reads |
| `catalog` | The catalog it was installed from; may be left out when one catalog's install has the name |

What it decides:

- With `skills`, the execution's catalog skills are exactly those, at those versions: the skill index of its system prompt lists them and `axlr_skill` serves them, and a catalog skill it does not pin is refused (`this execution's skills do not include …`). A call that names both a plugin and a catalog, as a model behind a strict schema must, reads the catalog's skill when the execution has it and otherwise the plugin's or the console's (`axlr/axlr-publish-tool`); only when neither has it is it refused, with both reasons. An empty list is an execution with no catalog skill. Without `skills`, an execution reads every installed catalog skill at its newest installed version, read when the model asks. The console's own and the plugins' skills are not catalog-versioned and stay as they are.
- A pin that is not installed ends the execution before its first request: `--exec` exits 1 with `the execution's skills are unavailable here: incident_triage 1.0.0 is not installed (installed: 1.1.0)`, and `CreateSession` answers `422 skills_unavailable`. A pinned version removed, or reinstalled from another bundle, since the session took it ends a later `--exec` or `--decide` the same way; on the service, `axlr_skill` refuses it with the reason.
- The session keeps the pins, resolved: `GetSession` shows each with its `catalog` and the `bundle_sha256` of the bundle installed when the execution began. Later turns and decisions read the same versions, a new `--skills` replaces them, and the successor sessions a context cap opens carry them. `--exec` says on stderr what it got: `skills pinned: axlr/incident_triage@1.0.0`.

## Routing per execution

A program lets AXLR choose the model of each request of an execution among candidates, by an objective and under constraints it keeps outside the model: `axlr-tui --exec --routing <file.json>` reads it (and `--decide --routing`), `CreateSession` takes it as `routing` and `GetSession` shows it. The file holds the object below, with or without the `routing` wrapper; an unknown field refuses it. A run or a session created without one takes `routing` from `settings.json`, when it has one, and a session that already has a routing keeps it.

```json
{"routing": {"candidates": ["qwen3.8-flash-next", "anthropic/claude-haiku-5.5"], "objective": "cost", "allow_remote_providers": false, "max_context_tokens": 32000, "max_request_usd": 0.05}}
```

| Field | Meaning |
|---|---|
| `candidates` | The models the execution may ask, 1 to 8, each once: `local_models` ids or OpenRouter ids. With `quality-first`, best first |
| `objective` | `cost`, `latency` or `quality-first` (required): how the candidates the constraints allow are ranked |
| `allow_remote_providers` | `false` keeps every request on this host; absent or `true` allows remote providers |
| `max_context_tokens` | A cap on the request's context for every candidate, on top of each model's own cap; absent or `0`, the models' caps alone |
| `max_request_usd` | A ceiling on what one request is expected to cost; absent or `0`, none |

The session's model stays what it was (the first candidate when the run or `CreateSession` names none); only each request goes elsewhere. A ceremony that asks a model of its own, such as the planner, keeps it.

What the constraints exclude, before any ranking, for each request:

| Constraint | A candidate is excluded when |
|---|---|
| Reach | No client can send to it: not a `local_models` entry, and no OpenRouter key |
| `allow_remote_providers: false` | It runs off this host. A model is on this host only when it is a `local_models` entry whose `url` names a loopback address: `localhost`, a name under `.localhost`, `127.0.0.0/8` or `::1`. A server elsewhere on the network, a native Anthropic or OpenAI entry and every OpenRouter model are remote |
| The window | The request, as AXLR counts it for that model, exceeds the model's context cap (a local model's `context_tokens` without its `max_output_tokens` and margin, three quarters of it when that limit is not set; a remote model's `prompt_tokens`), narrowed by `max_context_tokens` |
| `max_request_usd` | The request is expected to cost more than the ceiling, or its cost cannot be told: a remote model never seen to report a cost and absent from OpenRouter's catalog |

How the objective ranks the rest:

| `objective` | First is |
|---|---|
| `cost` | The candidate whose request is expected to cost least: a model on this host costs no dollars; a remote one its observed cost per token, else its OpenRouter catalog price, times the request's tokens and an answer's; a cost no one can tell ranks after every known one; ties go to the faster |
| `latency` | The candidate expected to finish the request soonest: its observed time per request, smoothed towards 10 seconds, and a tenth of its time to the first byte; ties go to the cheaper |
| `quality-first` | The first candidate the constraints allow, in the order given |

Under `cost` and `latency` the expected cost or time is per successful request: a model whose recent requests failed (one in twenty is assumed before any) ranks lower. Under every objective a model whose last three requests failed, the latest less than five minutes ago, ranks after every other until those minutes pass, then is tried again.

What the routing learns from: every model request AXLR makes, routed or not, adds what it consumed, its cost, how long it took and whether the provider failed it to a store shared by every console and service of the install (`<state>/model-stats.json`): the last 32 requests per model and provider, 8 providers per model, 64 models, none older than seven days. A request the caller cancelled says nothing of the model and is not kept. OpenRouter's catalog is read once per process, and only when a remote candidate's cost ranks it or meets a ceiling and none of its requests reported one; a routing without remote providers never reads it.

When the model fails:

- A request the provider fails or times out before showing anything (no text, no reasoning, no tool call) is sent again, once, to the next candidate in the ranking. The failed request stays in the ledger and the receipt as `failed`, the second is another request the budget counts, and both are in the events. A request that failed after its answer began, or that the caller or the budget stopped, is not sent again.
- A request no candidate may take (each excluded, or the only one failed) ends the execution `interrupted` with `error` `no candidate model of the execution's routing can take this request: <why>`; it is never sent to the session's model instead. When the only obstacle is the window, the turn continues in a successor session, as past a single model's cap, at the largest cap among the excluded candidates.

The session keeps the routing: later turns and `--decide` route under it without the flag, a new `--routing` replaces it, and the successor sessions a context cap opens carry it. `--exec` says on stderr what it got (`routing cost among qwen3.8-flash-next, anthropic/claude-haiku-5.5; remote providers not allowed`, followed, with Jev on, by `Jev is off for this execution: its routing allows no remote provider`) and, after a fallback, why (`qwen-8080 failed (…); the request goes to anthropic/claude-haiku-5.5`).

## Correlation

A program names the execution for its own records, and AXLR carries the ids unchanged: `axlr-tui --exec --correlation <file.json>` reads them (and `--decide --correlation`), `CreateSession` takes them as `correlation` and `GetSession` shows them. The file holds the object below, with or without the `correlation` wrapper; an unknown field refuses it. Each id is letters, digits and `-_.:/@+=`, at most 128 characters, and any may be left out.

```json
{"correlation": {"bot_id": "server-incident-investigator", "task_id": "task-789", "execution_id": "exec-1", "trace_id": "trace-abc"}}
```

Where the ids go, as given:

- Every `--exec --json` line carries a `correlation` object (absent without one), and the result repeats it in `correlation`.
- Every event the service journals for the session carries `correlation` in its payload: `operation.accepted`, `turn.started`, `text.delta`, the tool events, `approval.required`, `approval.decision`, `turn.completed`, `turn.interrupted`, `operation.failed`, `session.continued` and `session.closed`.
- Every record of the diagnostics trace the turn's loop writes carries `correlation`; in `--exec` the run's whole trace does, the adapters' records included.
- The turn's record in the session's MADE instance carries `correlation`, and its KMP entries are labelled `bot_id`, `task_id`, `execution_id` and `trace_id`: the turn entries, the close, the memories the execution writes with `axlr_remember` and the one Jev settles for a turn (until 30 November 2026 the last two carried only `session` and `ws`). A `kmp_write_memory` the model sends through `axlr_call_tool` carries the labels the model gives it.
- A successor session carries the correlation on.

The model never reads them: they are in no prompt, no guidance and no tool result.

## Artifacts

An execution hands over what it made, a report, a diff, a file, with the tool `axlr_deliver`, and AXLR lists it in the result's `artifacts` with what a control plane needs to fetch it and check it. The model calls it with:

| Argument | Meaning |
|---|---|
| `why` | Why it delivers this, one line |
| `name` | The deliverable's file name: letters, digits, `.`, `_` and `-`, at most 128 characters, starting with a letter or a digit, no `..` and no device name (`CON`, `NUL`…) |
| `media_type` | Its media type without parameters, `type/subtype` in lower case: `text/markdown`, `application/json`, `text/x-diff` |
| `description` | One line, at most 300 characters, saying what it is |
| `path` | A file of the workspace to deliver as it is: relative, inside the workspace once links are resolved, a regular file of at most 32 MiB |
| `content` | Or the deliverable's text inline, UTF-8, at most 256 KiB: AXLR writes it to `.axlr/deliverables/<session_id>/<name>` in the workspace |

Exactly one of `path` and `content` is given. Delivering a `path` reads the file and changes nothing; delivering `content` writes the one file under the deliverables folder, replacing an earlier delivery of the same name in the same session. The tool returns the artifact without its content, so the model's context does not grow with it.

How the levels judge a delivery, read as a `local_read` of the path or a `local_write` of the deliverables file:

| | `path` (a read) | `content` (a write) |
|---|---|---|
| `observe` | Allowed | Forbidden |
| `propose` | Allowed | Allowed when the name is a plan or a diff (`.md`, `.mdx`, `.txt`, `.rst`, `.diff`, `.patch`) |
| `act-with-approval` | Allowed | Allowed, with a decision |
| `act-within-policy` | Allowed | Allowed |
| Work mode `review` | Allowed | Refused: review mode changes no file |
| Work modes `writer`, `research` | Allowed | Allowed when the name is a document (`.md`, `.mdx`, `.txt`, `.rst`) |
| `--approve` | Approved, as a read | Approved as `local_write` would be: `local` or `all`, or the settings' rule for `local_write` |

An allow list must name `axlr_deliver` for an execution to deliver, as for any other tool; a rule may match its arguments (`{"name": "axlr_deliver", "arguments": {"path": "reports/**"}}`).

Each artifact, in the result and in the `artifact` event:

```json
{"name": "report.md", "media_type": "text/markdown", "size": 1834, "sha256": "9f2c…", "reference": ".axlr/deliverables/6c1f…/report.md", "description": "What failed and why", "source": "inline", "session_id": "6c1f…", "call_id": "deliver-1"}
```

| Field | Meaning |
|---|---|
| `name`, `media_type`, `description` | As the model gave them |
| `size`, `sha256` | The bytes delivered, hashed when the call ran |
| `reference` | The file's path relative to the workspace, with `/` separators: the control plane fetches it from the workspace the execution ran in |
| `source` | `file` for a delivered `path`, `inline` for `content` written under the deliverables folder |
| `session_id`, `call_id` | The call that delivered it |

The result lists every artifact of the sessions the execution spanned, in delivery order; a later delivery of the same `reference` replaces the earlier one. The file is the workspace's: AXLR does not keep a copy, so a file changed after its delivery no longer matches its `sha256`.

## Result

```json
{
  "schema": "axlr.execution-result/v1",
  "status": "needs_decision",
  "session_id": "6c1f…",
  "sessions": ["6c1f…"],
  "answer": "I will create the file now.",
  "pending": {"call_id": "exec-1", "tool": "local_exec", "arguments": {"program": "touch", "args": ["notes.md"], "why": "The person asked for it."}},
  "tool_calls": [
    {"call_id": "read-1", "tool": "local_read", "decision": "auto_approve", "status": "completed"},
    {"call_id": "exec-1", "tool": "local_exec", "status": "pending"}
  ],
  "usage": {"requests": 2, "prompt_tokens": 3120, "cached_tokens": 2048, "cache_write_tokens": 0, "completion_tokens": 96, "reasoning_tokens": 40, "cost_usd": 0.0021, "cost_requests": 2, "unmetered_requests": 0},
  "jev": {"calls": 1, "failed": 0, "cost_usd": 0.00012, "cost_calls": 1},
  "artifacts": [{"name": "plan.md", "media_type": "text/markdown", "size": 412, "sha256": "5e0b…", "reference": ".axlr/deliverables/6c1f…/plan.md", "description": "The steps before the file is created", "source": "inline", "session_id": "6c1f…", "call_id": "deliver-1"}]
}
```

| Field | Meaning |
|---|---|
| `schema` | `axlr.execution-result/v1`; check it before the fields |
| `status` | `completed`, `needs_decision`, `interrupted`, `failed` or `budget_exceeded` (below) |
| `session_id`, `sessions` | The session the execution ended in, and every session it spanned, first to last |
| `answer` | The last assistant message; empty when the turn gave none. A reply to a console follow-up that did no work is left out: the reply to the memory reminder never counts, and the reply to a Jev follow-up counts only when that follow-up called a tool other than `axlr_session` or `axlr_remember`, so a one-sentence "the answer is complete" does not replace the answer |
| `pending` | With `needs_decision`, or with `budget_exceeded` when the `tool_calls` limit refused a call: the call that waits, with its arguments |
| `error` | With `failed`, `interrupted` or `budget_exceeded`: why; a budget's error names the limit, `budget: requests 20 reached`, and a model that kept repeating a failure the tool, `tool loop: axlr_remember failed 3 times in a row with the same error, so the run stopped: …` (`with the same kind of error, so the run stopped; the last: …` when each quoted another value) |
| `tool_calls` | Every call of the session: `decision` is `approve`, `auto_approve` or `deny`; `status` is `pending`, `forbidden` (the execution's policy refused it outside the model), `denied`, `completed`, `failed` (a `local_exec` the runtime stopped at its timeout and saw gone included) or `uncertain` (interrupted after it may have run) |
| `usage` | The ledgers of the spanned sessions, summed; `cost_usd` sums the `cost_requests` that reported a cost, so with `cost_requests` 0 the cost is unknown, not zero (a local server or a ChatGPT subscription reports none); `unmetered_requests` counts the requests cancelled or failed without a usage report, whose tokens are estimates |
| `jev` | The execution's calls to Jev, the TypeSafe judge (the final check, `axlr_judge`, the settlement at a turn's end), which are no model requests and are not in `usage`: `calls`, `failed` (the ones Jev did not answer: an error, a refusal, a timeout, a cancellation), and `cost_usd`, the dollars of the `cost_calls` whose provider reported a cost (OpenRouter's `usage.cost`); `cost_usd` is null when none did, as through TypeSafe's own API (`jev.provider` `typesafe`), which reports no cost, so an unknown cost never reads as 0. Read from the sessions' receipt journals; absent when Jev was not called (since 19 December 2026, issue #318) |
| `artifacts` | What the execution delivered with `axlr_deliver` ([above](#artifacts)), in every session it spanned; empty when it delivered nothing |
| `correlation` | The execution's correlation ids, as given; absent without any |
| `warnings` | What the run could not do as configured, one line each, such as `Jev is unavailable for the rest of this console: TypeSafe refused: no API credits (HTTP 402)…`; absent when there is nothing to say (since 30 November 2026) |

| `status` | Meaning | `axlr-tui` exit code |
|---|---|---|
| `completed` | The turn ended in an answer | 0 |
| `needs_decision` | A call waits for a decision the run was not allowed to take; the session keeps it | 3 |
| `interrupted` | The turn stopped before its end (cancelled, the process died, a rate limit, a provider failure, no candidate of the routing could take the request, or an approved plan was left to the console's background, which ends with the run); the session can be resumed | 1 |
| `failed` | The loop returned an error, the provider refused the request in a way a resume repeats (the key, HTTP 401; the credits, 402; the request itself, such as an unknown model, 400), a plan the run started ended short (`plan <id> ended partial: …`), or the model kept repeating a failure (`tool loop: …`); the session is kept. Until 30 November 2026 a provider refusal ended `interrupted`. The session keeps the refusal, so `GetSession`'s `result` says `failed` too, until the next turn begins | 1 |
| `budget_exceeded` | A limit of the execution's budget ended it before the next request or call; the session can be resumed, its pending state intact | 1 |

Where the result is:

- `axlr-tui --exec --json` and `--decide --json` end with one line `{"type":"result","result":{…}}`, after the `completed`, `decision.required` or `failed` line and the [receipt](#receipt) line (a budget's end is a `failed` line with the budget's error, then the receipt, then the result with `budget_exceeded`). Without `--json`, stdout is the answer and the exit code the status.
- `axlr-serve` puts it in `GetSession` (`result`, null until a turn ends) and in the payload of the event that ends a turn: `approval.required`, `turn.completed`, `turn.interrupted` (the answer's end, a cancellation, a budget's end) or `operation.failed`. The service's `error` is the operation's error code, never its message; a budget's `error` is the budget's own text. A turn that stopped before it began, its budget spent or cancelled at once, ends in `turn.interrupted` with status `budget_exceeded` or `interrupted` and an empty `answer`, never the one of the turn before. An operation ends in exactly one of the four, or in `session.continued` when the context cap moves it to a successor, its last event but for `session.closed`, and the session takes its next turn as soon as that event can be read (since 25 December 2026; until then a Jev follow-up journaled a second `turn.completed`, a cancellation or a failure two ends, and a turn sent after the first was refused with `409`). One exception to the payload: the `turn.interrupted` or `turn.completed` the service journals at start, for a session a crash left without its end, carries the status alone; read that session's result from `GetSession`.

## Receipt

The receipt is the execution's account for an audit: every model request with its model, provider, usage and cost, every tool call with hashes of what it was given and what it returned, Jev's calls and their cost, and what the execution ran under. It is read from the session and its receipt journal, which AXLR writes as each request and call starts and ends, so it survives a restart: a request or call the process died in is listed as such.

```json
{
  "schema": "axlr.execution-receipt/v1",
  "status": "completed",
  "session_id": "6c1f…",
  "sessions": ["6c1f…"],
  "started_at": "2026-10-25T09:14:02.118Z",
  "ended_at": "2026-10-25T09:14:31.904Z",
  "policy": {"level": "observe", "sha256": "41aa…"},
  "budget": {"sha256": "c3d0…", "limits": {"seconds": 900, "requests": 20, "tool_calls": 60, "usd": 0.5}},
  "sandbox": {"sha256": "a1c4…", "profile": "process", "egress": "allowlist", "allow": ["api.github.com:443"]},
  "routing": {"sha256": "79e7…", "objective": "cost", "candidates": ["qwen-8080", "anthropic/claude-haiku-5.5"], "allow_remote_providers": true},
  "skills": {"sha256": "7d02…", "pins": [{"name": "incident_triage", "version": "1.0.0", "catalog": "axlr", "bundle_sha256": "b81f…"}]},
  "correlation": {"bot_id": "server-incident-investigator", "task_id": "task-789"},
  "requests": [
    {"session_id": "6c1f…", "index": 1, "started_at": "2026-10-25T09:14:02.296Z", "duration_ms": 3, "status": "failed", "model": "qwen-8080", "route": "ranked", "provider": "qwen-8080", "prompt_tokens": 0, "cached_tokens": 0, "cache_write_tokens": 0, "completion_tokens": 0, "reasoning_tokens": 0, "cost_usd": null, "unmetered": false},
    {"session_id": "6c1f…", "index": 2, "started_at": "2026-10-25T09:14:02.301Z", "duration_ms": 2310, "status": "completed", "model": "anthropic/claude-haiku-5.5", "route": "fallback", "provider": "Anthropic", "prompt_tokens": 3120, "cached_tokens": 2048, "cache_write_tokens": 0, "completion_tokens": 96, "reasoning_tokens": 0, "cost_usd": 0.0021, "unmetered": false}
  ],
  "tool_calls": [
    {"session_id": "6c1f…", "call_id": "read-1", "tool": "local_read", "arguments_sha256": "0b6e…", "outcome_sha256": "e3b4…", "decision": "auto_approve", "status": "completed", "started_at": "2026-10-25T09:14:04.650Z", "duration_ms": 3}
  ],
  "compactions": 0,
  "total": {"requests": 2, "prompt_tokens": 3120, "cached_tokens": 2048, "cache_write_tokens": 0, "completion_tokens": 96, "reasoning_tokens": 0, "cost_usd": 0.0021, "cost_requests": 1, "unmetered_requests": 0},
  "jev": {"calls": 1, "failed": 0, "cost_usd": 0.00012, "cost_calls": 1},
  "complete": true
}
```

| Field | Meaning |
|---|---|
| `schema` | `axlr.execution-receipt/v1`; check it before the fields |
| `status`, `error`, `session_id`, `sessions`, `correlation` | As in the result; `error` is absent when the execution ended without one |
| `started_at`, `ended_at` | When the execution began (the budget's start, else the session's first message or record) and its last record, in UTC |
| `policy` | The execution's policy: its `level` and the `sha256` of its compact JSON as the contract writes it (`{"level":…,"tools":{…}}`, fields in the order above, argument patterns by name); absent without one |
| `budget` | The execution's budget: its `limits` and the `sha256` of their compact JSON (`{"seconds":…,"requests":…,"tool_calls":…,"usd":…}`, zero limits left out); absent without one |
| `routing` | The execution's routing: its `objective`, `candidates` and `allow_remote_providers`, and the `sha256` of its compact JSON as `GetSession` shows it (`{"candidates":[…],"objective":…,"allow_remote_providers":…,"max_context_tokens":…,"max_request_usd":…}`, zero constraints left out); absent without one |
| `sandbox` | The execution's sandbox: its `profile`, `egress` and `allow`, and the `sha256` of its compact JSON as `GetSession` shows it (`{"profile":…,"egress":…,"allow":[…],"writable":[…],"readable":[…],"container":{…}}`, the egress spelled out, each destination as the contract reads it: lower case, no trailing dot, empty lists left out); absent without one |
| `skills` | The execution's pinned catalog skills: each `name`, `version`, `catalog` and `bundle_sha256`, and the `sha256` of the pins' compact JSON as `GetSession` shows them; absent without pins. Which version an `axlr_skill` call read is in its result, whose digest is the call's `outcome_sha256` |
| `requests` | Every model request of the spanned sessions, in order. `index` counts from 1 in each session; `model` is the one asked for, the one the routing chose when the execution has one, and `provider` who served it, when the endpoint says; `route` is `ranked` (the routing ranked it first), `fallback` (the one ranked first failed and this one took the request again) or `retry` (the provider failed the request before showing anything, with an error that may pass, and the same model was asked again: up to two retries, 2 and 8 seconds after the failure, each counted by the budget; a routing with another candidate falls back instead), absent otherwise. `status` is `completed`, `failed`, `cancelled` or `interrupted` (the process died during it: tokens and cost unknown). `cost_usd` is null when the request reported none; `unmetered` marks a request whose tokens are estimates |
| `tool_calls` | Every call of the spanned sessions, in order, as the result's `tool_calls` with `arguments_sha256` (the call's arguments as the session keeps them, compact JSON), `outcome_sha256` (its result's text; absent while pending), and `started_at` and `duration_ms` for a call that ran (absent for one refused, or one that never ended) |
| `compactions` | How many times a local model's request was cut to fit its window, each a `context.compacted` line of `--json` (0 when none was; until 19 December 2026 a cut was in the trace only) |
| `total` | The requests above, summed as the result's `usage` is |
| `jev` | Jev's calls, as in the result: every call journaled as it ends, with how it ended and its cost, so it survives a restart; absent when Jev was not called. |
| `complete` | True when every request the sessions' ledgers counted and every call that ran is itemized; false for a session that predates receipts, a journal line a crash cut or a journal past its bound (4 MiB a session) |

The receipt covers the whole session, every turn of it, as the result's `tool_calls` do. A request the process died in is in no ledger: the receipt lists it `interrupted` and counts it in `total.requests` and `total.unmetered_requests`, so its `total` can exceed the result's `usage` by those requests.

Where the receipt is:

- `axlr-tui --exec --json` and `--decide --json` write one line `{"type":"receipt","receipt":{…}}` just before the result line.
- `axlr-serve` puts it in `GetSession` (`receipt`, null until a turn ends), over that session's own requests and calls; a successor's receipt is read from the successor.

## Events

| `axlr-tui --json` line | `axlr-serve` journal | When |
|---|---|---|
| `session` | `turn.started` | The turn starts (again in each successor) |
| `model.routed` | `model.routed` | The routing sent a request to `model`: `route` `ranked`, or `fallback` with `from` (the model that failed) and its `error`; or `retry`, with `from` and `error`, when a request that failed in passing goes to the same model again |
| `reasoning` | — | Readable reasoning as it streams |
| `text` | `text.delta` | Answer text |
| `steered` | — | A message from `--steer-file` went to the model: its `text` |
| `tool.requested`, `tool.completed` | `tool.requested`, `tool.completed` | A call is made, and its outcome recorded. Every call has its `tool.requested` before its `tool.completed`, one refused before it runs included (until 30 November 2026 a refused first call of an answer had only `tool.completed`). On the command's lines `tool.requested` carries the call's `arguments`, compact, left out past 8 KiB, and both lines carry `plugin_tool` (`plugin/tool`) when the call reaches a plugin's tool, by its name, its opaque `mcp_…` alias or through `axlr_call_tool`; `tool.requested` carries `corrects`, the id of the refused call, when the model [corrected](console.md#correcting-a-refused-call) that one's arguments instead of sending them again; and `tool.completed` its `status` (`ok` or `failed`) and, when failed, its answer as `error`, on one line (its lines joined with ` \| `) and at most 2 KiB, a longer one keeping its beginning and its end with ` … ` between (until 12 November 2026, its first line and 240 characters) |
| `artifact` | `artifact` | `axlr_deliver` delivered an artifact: the line's (or payload's) `artifact`, after its `tool.completed` |
| `context.compacted` | — | A local model's request was cut to fit its window, once per cut (the requests that send the same cut again write none): its `compaction` has `request` (as the receipt's `requests[].index`), `bytes_before` and `bytes_after` (the messages as projected and as cut), `tokens_before`, `tokens_after` and `cap_tokens` (estimated), `shortened` (at most 20 `{call_id, tool}`, oldest first) and `shortened_count`, `checkpoint` (`from` and `until`, the transcript messages one checkpoint replaced) when earlier turns gave way to one, and `folded` when the oldest steps of the turn folded into one note. The request ends with a console note to the model naming the same results |
| `session.continued` | `session.continued` | The context cap opened a successor |
| `jev.final_check` | `jev.final_check` | Jev's final check of an answer that was due ended: `status` `passed`, `doubted` (the model gets one follow-up), `failed` (with its `error`; the answer stands unchecked) or `skipped` with its `reason` (`tool_calls_spent`, `model_requests_spent`, `person_decided`, `jev_refused`, `requests_on_host`, `evidence_too_large`, `evidence_unreadable`). Until 19 December 2026 a skip left no line (issue #315) |
| `decision.required` | `approval.required` | A call waits |
| `completed` | `turn.completed` | The answer ended the operation, Jev's final check and its follow-up included |
| `failed` | `turn.interrupted`, `operation.failed` | The turn was cancelled or the budget ended it (`turn.interrupted`), or it failed (`operation.failed`) |
| `receipt` | (in `GetSession`) | The execution ended: its receipt, before the result |
| `result` | (in the payload above) | The execution ended |

A call the console approves by itself, such as a read of the workspace, goes from `tool.requested` to `tool.completed` with nothing between: `decision.required` and `approval.required` appear only when the execution stops for a decision, once, as the event that ends it.

Every line and every payload carries the execution's `correlation` when it has one. The service's events are durable and resumable (`StreamEvents` with a cursor); the command's lines are written once. The [transport parity ledger](transport-parity.md) lists the service's verbs on HTTP, gRPC and MCP.

## Guarantees

- A tool call never runs on the model's say-so: the execution's policy, the run's approval level, the settings' rules, the work mode and the destructive list decide. A call the policy forbids is refused outside the model, and a call none of them approves ends the execution in `needs_decision`.
- The result is written once, after the session is saved, so a reader that sees it can continue the session.
- On the service, a turn, a decision and a direct call are idempotent on their key, revisions guard decisions and cancellation, and a session interrupted by a crash, in a model request or in a tool's run, is journaled `turn.interrupted` at the next start.
- Past the context cap the execution continues in a successor; the result names every session, and their usage is summed. The successor is the same execution: it carries the policy, the budget with what was spent, the sandbox, the pinned skills, the routing and the correlation. A plan's workers, a repair or improvement session and an exported bundle carry them too.
- A routing is kept outside the model: no request goes to a candidate its constraints exclude, a routing without remote providers sends nothing off the host, and a request no candidate may take is refused, never sent to another model. Jev answers off the host (through OpenRouter, or at TypeSafe), so under a routing without remote providers the console does not ask it: no `axlr_judge`, no final check, no settlement, and the memory reminder stands in for the settlement (until 30 November 2026 the final check still sent the turn to TypeSafe). What an MCP server sends on its own, such as KMP's TypeSafe judges in its store's `typesafe.json`, is that server's configuration. A ceremony that asks a model of its own (the plan's planner, `plan.model`) is not ranked among the candidates, but under a routing without remote providers its request goes only to a model on this host and is otherwise refused (`no candidate model of the execution's routing can take this request: the ceremony's model … runs off this host…`); until 30 November 2026 it went to the planner wherever it ran.
- The budget is kept outside the model: a limit reached refuses the next request or call before it is made, whatever the model asked for, and the session stays resumable.
- An execution with pinned skills reads those versions or does not start: a pin this host has not installed ends it before its first request, and a newer version installed meanwhile changes nothing for it.
- A command of an execution with a sandbox runs under that sandbox or not at all: a sandbox the host cannot give ends the execution before its first request, and the allow list is the only way out of a sandbox without the network.
- The receipt is journaled as each request and call starts and ends, before the next step: a restart loses none of what ran, and a request or call cut by the restart is listed as interrupted or without its end.
