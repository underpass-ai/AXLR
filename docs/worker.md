# One-request JSON worker

`cmd/axlr` is a small process boundary for a host that wants one local operation at a time. It consumes one JSON document on stdin and returns one JSON document on stdout. It does not manage a conversation, select a model or run an approval UI. The host owns those decisions.

## Run it

```bash
GOWORK=off CGO_ENABLED=0 go build -trimpath -o /tmp/axlr ./cmd/axlr
printf '%s\n' '{"protocol_version":1,"request_id":"read-1","tool":"read","arguments":{"path":"README.md"}}' |
  /tmp/axlr --root "$PWD" --profile trusted-local
```

`--root` must name an existing workspace and `--profile` must be `trusted-local`. `--env KEY=VALUE` sets the complete environment for local `exec` children; it is repeatable. A plugin can be registered with repeatable `--plugin /absolute/path/manifest.json` and `--plugin-env ID:KEY=VALUE`. Avoid putting secrets directly in command-line values, which other host processes may see.

## Request shape

```json
{
  "protocol_version": 1,
  "request_id": "read-1",
  "tool": "read",
  "arguments": {"path": "README.md"}
}
```

`request_id` is a nonempty correlation ID, not a deduplication key. The worker rejects unknown fields, extra JSON documents and request bodies over 4 MiB.

| Tool | Arguments | Main output |
|:--|:--|:--|
| `read` | `path`, optional `offset_bytes` and `max_bytes` | UTF-8 `content`, byte offsets, `truncated` and a full-file SHA-256 when complete |
| `write` | `path`, `content`, `mode` (`create` or `replace`); `expected_sha256` for replacement | `written_bytes` and `content_sha256` |
| `edit` | `path`, `old_text`, `new_text`, optional `expected_sha256` | `written_bytes` and `content_sha256` |
| `exec` | `program`, optional `args`, `cwd`, `stdin`, `timeout_ms` and `max_output_bytes` | `exit_code`, `stdout`, `stderr`, capture counts, and `timed_out` on a command stopped at its timeout |
| `search` | `pattern`, optional `path`, `glob`, `literal`, `ignore_case`, `context_lines`, `max_results`, `offset` and `max_bytes` | `matches` (`path`, `line`, `column`, `text`, `before`, `after`), `files_scanned`, `files_skipped`, `next_offset`, `truncated` and `limit_reached` |
| `list` | Optional `path`, `glob`, `recursive`, `max_depth`, `max_entries`, `offset` and `max_bytes` | `entries` (`path`, `type`, `size` of files), `next_offset`, `truncated`, `limit_reached`, and `depth_limited` with `dirs_not_entered` and `dirs_not_entered_more` |
| `plugins.list` | Empty object | Allowed tools with plugin ID, name, description and schemas |
| `plugins.call` | `plugin_id`, `tool_name` and an `arguments` object | MCP `content`, optional `structured_content` and `is_error` |

File paths are relative to the workspace. AXLR anchors file operations through `os.Root` and refuses escapes through `..` or symlinks. Reading a symlink whose target remains inside the root is permitted; editing requires a regular file at the requested path. `cwd` is checked against the workspace, but the executed program has the host account's OS access. `program` and `args` are argv, without an implicit shell; choose `/bin/sh` explicitly if shell syntax is required.

`search` and `list` walk the workspace through the same root, depth first in byte order of name, and never follow a symlink: `list` reports one as `symlink`, `search` passes over it, and a `path` that is a symlink is refused by `search` and described by `list`. `path` defaults to the workspace and may end with a separator. `search` matches each line against a Go RE2 `pattern` (text when `literal` is true, case-insensitive with `ignore_case`) and reports the first match of a line with its 1-based byte `column`; a line, or a context line, longer than 300 bytes is cut at character boundaries around the match, each cut end marked with `…` and the match with `truncated`. It never enters `.git`, `.axlr` or `.kernel` below `path` (the console's session exports and the KMP store; until 14 October 2026 only `.git`), reads only regular files, and counts as `files_skipped` a file over 1 MiB, one with a NUL byte in its first 8 KiB, one that is not UTF-8 and a directory it cannot read. `glob` filters with `path.Match`: a pattern without a slash (`*.go`) matches the base name at any depth, one with a slash (`tui/*.go`) the workspace-relative path, and a leading `**/` lets the rest match below any directory. `list` lists `.git` but does not enter it, and leaves `.axlr` and `.kernel` out of a listing of their parent (until 14 October 2026 it listed them, and the model offered to explore the KMP store); a `path` inside them is listed; `max_depth` applies when `recursive` is true (default 3, at most 8). A recursive `list` that reaches `max_depth` with a directory it does not enter, one holding entries other than `.axlr` and `.kernel`, reports `depth_limited: true` and names it in `dirs_not_entered`, at most 20 a page and `dirs_not_entered_more` counting the rest; a directory is named on the page that holds the entry after it in the walk, or on the last page, so paging names each once. `truncated` speaks only of pages. `offset` skips that many matches or entries and `next_offset` is present when more follow; a page holds at most `max_results` (default 50, at most 200) or `max_entries` (default 200, at most 500) and `max_bytes` of encoded output (default 64 KiB, at most 1 MiB), and always one item. A search stops after 20,000 files or 64 MiB read, and a listing after 20,000 entries, with `limit_reached`; offsets cannot reach past that point, so narrow `path` or `glob`. `.gitignore` is not read.

`write` in `create` mode never overwrites a destination. `replace` needs the SHA-256 of a previously observed full file. `edit` replaces exactly one literal occurrence; zero or multiple matches are conflicts. These checks do not create a transaction against concurrent external writers. A host should serialize its mutations.

Default `read` size is 64 KiB and its maximum is 1 MiB. Editable files are capped at 1 MiB. Default combined process-output capture is 256 KiB, maximum 1 MiB; excess output is drained and counted. Default process timeout is 30 seconds, maximum five minutes. A request over either maximum is rejected with the limit it exceeded (`timeout_ms 600000 exceeds the 300000 ms limit`). The console's `local_exec` schema states the default and both maxima, on the tool and on `timeout_ms`, and the console checks local tool arguments against their schema before it shows an approval card, so such a call is refused before the person approves it. It also runs, before the card, the runtime's own checks that read no file, with the runtime's messages: a `path` relative to the workspace, an `expected_sha256` that is a SHA-256 digest, `create` without it and `replace` with it, and a non-empty `old_text`. (Until 14 October 2026 a `replace` without `expected_sha256` raised a card, the person approved it, and only then was it refused, so the person approved the same content twice.) A serialized response above 4 MiB becomes a `response_too_large` failure because JSON escaping can expand content.

## Responses and exit codes

Every response includes `protocol_version`, `request_id`, `tool`, `status`, UTC start and finish times, and `duration_ms`. It contains either `output` or an `error` with stable `code` and English `message`, except a `timed_out` `exec` whose stop the runtime saw, which carries both.

An `exec` past its `timeout_ms` is killed with its process tree. When the runtime sees it gone (the kill reached the process group, the program was reaped, every holder of its stdout and stderr closed them before the one-second wait for them ran out, and a container sandbox removed its container), the response is `timed_out` with `error.code` `timeout`, a message naming the timeout and the largest one allowed (`process timed out after 30000 ms and was stopped; … run it again with a larger timeout_ms, at most 300000`, or, at the maximum, to run a narrower command), and `output` with what the command wrote until then, its `exit_code` (`-1` for a killed process) and `timed_out: true`: a definite end, like a nonzero exit. On Windows the kill counts only when `taskkill /T` stopped the tree. Without that proof, as when a child left the process group with its output still open, the response is `timed_out` with no `output` and `process timed out; prior effects may remain`, and the effect stays unknown. A process that left the group and closed its output is not followed, after a timeout as after an exit. Until 19 December 2026 every timeout was the second kind, and the console paused a turn on a `cargo test` cut at the default 30 seconds.

| Status | Meaning |
|:--|:--|
| `completed` | AXLR observed the operation complete; an `exec` exit code may still be nonzero and an MCP result may have `is_error: true` |
| `rejected` | The request or arguments did not pass validation or policy |
| `failed` | The operation failed during execution |
| `cancelled` | Cancellation was observed |
| `timed_out` | The deadline was reached |

The process exits `0` for a valid protocol request even when the operation fails, `2` for malformed protocol input when it can emit a rejection, and `1` for a fatal worker or response-write failure. Cancellation and timeout do not undo effects. If the worker disappears without a complete response, the host must treat the effect as unknown and reconcile before retrying.

## External tools

The worker accepts version 1 MCP manifests for stdio or Streamable HTTP. No directory is scanned. The manifest's `allow_tools` list controls which currently advertised names can be called; `["*"]` explicitly allows every advertised tool. Plugin sessions close after the single response. See [Plugins and MCP](plugins.md) for manifest and environment rules, and [Go library](library.md) for a long-lived manager.
