# Working on crew-agent

How the plugin works and its rules: [DEVELOPMENT.md](DEVELOPMENT.md). What it guarantees: [CONTRACT.md](CONTRACT.md).

- Branch from `dev` and open the pull request against `dev`; a maintainer pushes a change that leaves the version alone straight to `dev`. Never push to `main`: it moves only by a release pull request from `dev`.
- Fixes that bump the version wait on `next`, behind its draft pull request to `dev`: one commit per fix, the version bumped once per batch. Never mark it ready or open a pull request to `main` unasked.
- Run `make -C go check` before you push.
- A change to `go/` bumps `version` in `.claude-plugin/plugin.json`: patch for a fix, minor for new behaviour.
- A change to what a job takes or leaves changes `CONTRACT.md` in the same pull request.
- Never commit built binaries, tokens, or real hosts, models, projects or paths.
