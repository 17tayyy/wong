# Notes from the CLI

A person, or an agent on their behalf, writes notes into the brain with `wong note write`, reads them with `wong note show` and `wong note search`, and checks them against their sources with `wong check`.

## Sub-features

- `note-write` creates a note from its body on stdin and adds it to the shelf's `MEMORY.md`.
- `note-refuse` refuses a note that repeats a subject on the same shelf, a new spelling of a tag in use, or a `[[link]]` to no note.
- `note-show` prints a note by name.
- `note-search` lists the notes that match words, the best first.
- `check` reports notes that contradict their sources.

## How to get to it (user POV)

- `wong note write --to <project|me> --name … --description … --kind … < body.md`
- `wong note show <name>`, `wong note search <words>…`
- `wong check`

## Driving it with wong-trial

Preconditions: a seeded trial (`$S init && $S seed`); the server is not needed.

- **Write.** `echo "acme-api deploys with make release." | $S wong note write --to acme --name deploy-steps --description "How acme-api deploys" --kind reference --tag deploy`. Exit 0, stdout `wrote projects/acme/deploy-steps.md`.
- **Second view.** `$S wong note show deploy-steps` prints the frontmatter with `kind: reference`, `scope: project:acme` and the body; `$S brain` lists `projects/acme/deploy-steps.md`.
- **Refuse a repeat.** `echo "Same." | $S wong note write --to acme --name stripe-retry-keys --description "Retrying a failed charge without the idempotency key charges twice" --kind pitfall`. Non-zero exit and stderr `this looks like the same subject as projects/acme/stripe-retries.md …`.
- **Search.** `$S wong note search idempotency` lists `stripe-retries` first.
- **Check.** `$S wong check` says `checked N notes: 0 stale …`. Remove the cited file and commit it in `<run>/home/code/acme-api`, run `$S wong check` again: both acme notes are reported as citing a deleted file.

## Gotchas

- `$S seed` already ran `wong check`; its line says `skipped: Linear issues: there is no Linear key`, which is expected without Linear.
- `note write` answers with related notes it does not link yet; that is advice, not an error.
- Removing the cited file changes the seed for the recipes that follow: `$S cleanup` and seed again afterwards.
