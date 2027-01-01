# Tamago SDK

The Tamago SDK lets your application talk to the [Tamago API](https://tamagoapi.com).
Each package gets a payload for sensor, utmvc or reese84 with one call. It also reads
the site's page and walks a whole visit.

| Language | Install it |
|---|---|
| [Rust](rust/README.md) | `cargo add tamagoapi` |
| [Go](go/README.md) | `go get github.com/tamagoapi/tamago-sdk/go` |
| [Python](python/README.md) | `pip install tamagoapi` |
| [TypeScript and JavaScript](typescript/README.md) | `npm install tamagoapi` |

Version 0.2.0 covers sensor, utmvc and reese84. SBSD follows in a later version.
[NAMES.md](NAMES.md) lists what you call
and each failure, the same in all four languages.

Another language, or a coding agent that writes the call for you? Give the agent the
[caller skill](caller-skill/tamago-caller/SKILL.md): the folder
`caller-skill/tamago-caller` in the Agent Skills format. With it, the agent
writes or fixes the part of your program that calls Tamago, with the SDK or by hand.

Questions? Join our [Discord server](https://discord.gg/sUUHb6Cqg2)
or email [support@tamagoapi.com](mailto:support@tamagoapi.com).

## Contributing

After cloning, enable the pre-push hook in this checkout:

```sh
git config core.hooksPath .githooks
```

Run `./check` with Python 3, Git, Go, a C compiler, Rust from `rustup`, OpenSSL,
[uv](https://pypi.org/project/uv/) and Node 22, 24 and 26 in a full clone, with
all three Node versions on the `PATH`. `./check files` checks the files and
commit history alone, `./check skill` the caller skill against the shared cases,
and `./check cases` the languages against
[the shared cases](cases/README.md). `./check rust`, `./check go`,
`./check python` and `./check typescript` check one SDK on each version of its
language it names. `./check packages` publishes all four packages to stand-in
registries on your computer, installs each into an empty folder and runs its
example. The hook checks the history of
each branch you push. Run `./test-check` to exercise the checks on files and
history against a temporary local repository.

The version of all four packages stands in `VERSION`. A pull request that changes
it adds that version's line to the top of the list in [CHANGELOG.md](CHANGELOG.md),
such as `- 1.2.3: What it changes.`, and its merge publishes the packages. If that
stops halfway, run its failed jobs again: what is already published is skipped.
