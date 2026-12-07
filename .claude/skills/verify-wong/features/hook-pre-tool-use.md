# Notes on a file

Before Claude Code's agent reads or edits a file, wong shows it the notes that cite that file or its folder, or apply to it: pitfalls first, and marked when they look outdated.

## Sub-features

- `cited` lists the notes whose `sources` cite the file or its folder.
- `pitfall-first` puts pitfalls first and says `a pitfall`.
- `outdated` adds `it contradicts its sources: …` under a note that does.
- `silent` prints nothing for a file no note is about.

## How to get to it (user POV)

- In Claude Code, the agent calls Read, Edit or Write on a file: the PreToolUse hook runs `wong hook pre-tool-use --agent claude` with the tool call's JSON on stdin, and Claude Code adds `hookSpecificOutput.additionalContext` to the agent's context.

## Driving it with wong-trial

Preconditions: a seeded trial.

- **Edit a cited file.** `$S hook pre-tool-use "$($S payload pre-tool-use Edit app/billing/webhooks.py)"`. Exit 0; stdout is `{"hookSpecificOutput":{"additionalContext":"wong: notes of the brain's project \"acme\" cite app/billing/webhooks.py or its folder, …\n- stripe-retries (~/.wong/projects/acme/stripe-retries.md), a pitfall: …\n- billing-webhooks (…): …\n","hookEventName":"PreToolUse"}}`.
- **Read it.** The same with `Read`: the same notes.
- **A file no note is about.** `$S hook pre-tool-use "$($S payload pre-tool-use Read README.md)"`: empty stdout, exit 0.
- **Marked for review.** Change `app/billing/webhooks.py` and commit it in the acme-api repo, run `$S wong check`, then `WONG_TRIAL_SESSION=trial-2 $S hook pre-tool-use "$(WONG_TRIAL_SESSION=trial-2 $S payload pre-tool-use Edit app/billing/webhooks.py)"`: both notes carry `- to review: acme-api/app/billing/webhooks.py changed on <date>`, and the context ends with `Check a note marked so against its sources …`.

## Gotchas

- wong shows each note once per session: a second pre-tool-use with the same `session_id` leaves out the notes already shown (it remembers them in `.wong/.wong/shown/<session_id>`). Set `WONG_TRIAL_SESSION` to a new id for a fresh session.
- The marks come from the last `wong check`, not from the hook itself: run `$S wong check` after changing the repo.

- The file path is absolute in Claude Code's JSON; the payload helper makes relative paths absolute from the acme-api repo.
- The repo must be linked (the seed does it), or wong does not know which project the file belongs to and prints nothing.
- The output is one JSON line with no trailing newline.
