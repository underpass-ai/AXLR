# env_example

Makes a `.env.example` from a `.env` given inline, so the file of settings can be committed
without its values.

Each line is read the way python-dotenv and docker compose read it:

- blank lines are copied, and `#` comments too, except what looks like a value or a credential
  in them (see below);
- `KEY=value`, `KEY = value` and `export KEY=value` keep their key, spacing and `export`;
- a value in single, double or back quotes keeps its quotes (`KEY="<url>"`); it may span
  several lines and becomes one line; a backslash escapes the next character in all three;
- an inline comment after an unquoted value (` # …`) or after the closing quote is kept;
- a commented-out assignment (`# OLD_TOKEN=…`, `# spring.datasource.password=…`) is kept as a
  comment with its value replaced too;
- in any other comment, also at the end of a line, the text after an assignment
  (`# use DB_PASS=… for tests`) or after a word such as `password:` becomes `<removed>`, and so
  do URLs with a password, known credential shapes and long random-looking words; those line
  numbers are listed in `cleaned_comments`;
- any other line is replaced by `# (line N removed: …)` because it might hold a value.

With `hints: true` (the default) the value becomes a type hint: `<url>`, `<number>`,
`<boolean>` (true/false/yes/no/on/off), `<email>`, `<host>` (an IP, `host:port` or
`localhost`), `<path>`, `<interpolated>` (it refers to `${OTHER}` or `$OTHER`), `<secret>` or
`<string>`. `<secret>` is used when the key looks like a secret (`PASSWORD`, `SECRET`,
`TOKEN`, `API_KEY`, `ACCESS_KEY`, `PRIVATE`, `AUTH`, `SALT`, a name ending in `_KEY`…), when
the value has the shape of a known credential (AWS access key id `AKIA…`/`ASIA…`, GitHub
`ghp_…`/`github_pat_…`, Slack `xox…-`, `sk-…` API keys, Stripe `sk_live_…`, Google `AIza…`, a
JWT, a PEM private key header, a URL with `user:password@`), or when it is a long
random-looking string (24 characters or more, Shannon entropy at least 4 bits per character).
An empty value stays empty. With `hints: false` every value is left empty.

The output gives the `example` text, each variable with its line, hint, quoting and flags,
the `duplicates` (keys defined more than once; most loaders keep the last), and the
`suspicious` entries. No field of the output contains an assigned value: hints, flags
and line numbers only.

The tests are hand-checked: the first one compares the whole generated file with the
expected text, which is how the suite shows that no value (a password in a URL, an API key,
AWS's documented example key id `AKIAIOSFODNN7EXAMPLE`, a commented-out token) survives,
since the runner can only check what is present, not what is absent. The tests about comments,
escaped quotes and private keys do the same.

Limits: **read the comments before sharing the file**: a password written as plain words
(`# the password is hunter2`) cannot be told from any other word and is copied. Comments can lose
harmless text after an `=` too. The secret detection is heuristic, in both directions (a secret with an innocent
name and an ordinary-looking value gets `<string>`); a single-quoted value spanning lines is
read as multi-line like a double-quoted one; no variable expansion is performed.
