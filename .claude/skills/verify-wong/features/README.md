# wong verification map

The maintained source for verifying what a person sees of wong. Read this index before driving, then use the matching feature file as the recipe. `$S` is `.claude/skills/verify-wong/scripts/wong-trial`, run from the repository root.

## Baseline preconditions

- `$S init`, `$S seed` and, for anything that needs a server, `$S serve` ran from an empty trial, and `$S doctor` shows no `FAIL`.
- The brain holds `me/use-uv.md`, `projects/acme/stripe-retries.md` and `projects/acme/billing-webhooks.md`; the repo `<run>/home/code/acme-api` is linked to `acme`.
- Never drive the user's `~/.wong`, the server on 8787 or wong cloud: every wong call goes through `$S`.

## Driving conventions

- Start every recipe from the seeded trial unless its preconditions say otherwise; a recipe that changes the brain says how to undo it, or ends with `$S cleanup`.
- CLI and hooks: run them through `$S wong …` and `$S hook …` so each step is recorded. Run commands that depend on the repo from `<run>/home/code/acme-api`.
- Dashboard: drive it with `$S panel`; for an interaction beyond capturing pages, add steps to `scripts/panel.mjs` using roles and accessible names (`getByRole`, `getByLabel`), never CSS positions.

## Proof and skip reporting

- CLI and hook proof: the recorded `NN-*.txt` with command, stdin, stdout, stderr and exit code.
- Dashboard proof: the screenshot and ARIA snapshot of the page, and of the page before the action when there is one.
- A change to the brain is proved twice: the command's output and a second view (`$S brain`, `$S wong note show`, or the dashboard after `$S wong push`).
- Report a path that could not be reached with the command tried and what was missing. Never report it as verified through another path.

## Feature entry contract

Each feature file starts with an H1 and one paragraph on the user-visible behaviour, then four H2s in this order: `Sub-features`, `How to get to it (user POV)`, `Driving it with wong-trial`, `Gotchas`.

## Features

- [Notes from the CLI](./cli-notes.md): write, show, search and check notes in a throwaway brain.
- [Sync with the server](./server-sync.md): connect a machine with a token, push and pull against the trial server.
- [Dashboard](./dashboard.md): sign in with a token, the library, a note and the graph.
- [Session start](./hook-session-start.md): what Claude Code's agent is told when a session starts in a linked repo.
- [Notes on a file](./hook-pre-tool-use.md): the notes an agent sees before it reads or edits a file.
- [Notes on a message](./hook-user-prompt-submit.md): the notes each message of the user brings, and `wong eval`.
- [Asked to save](./hook-stop.md): what wong asks the agent, once a session, when it did work and saved no note.
- [Notes read](./note-reads.md): the reads each session sends at its end, the `Most read` of each `MEMORY.md` and of the dashboard, and how a sealed brain keeps them on the machine.
