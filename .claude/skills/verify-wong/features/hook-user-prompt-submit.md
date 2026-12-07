# Notes on a message

When the user sends a message in Claude Code, Codex or Cursor, wong adds to the agent's context the notes of the repo's project that have to do with what the message says or the files it names: at most 5, scoring at least 6 and 0.8 of the best one, each once per session. A message on nothing the brain knows adds nothing. `wong eval` measures the same search against a file of cases.

## Sub-features

- `topic` brings the notes whose name, description, tags or keys share the message's words.
- `file` brings the notes that cite or apply to a file the message names.
- `once` leaves out the notes the session was already shown, by this hook or by pre-tool-use.
- `silent` prints nothing for an unrelated message, an empty one, or a folder outside a linked repo.
- `eval` prints, per case and in total, how many wanted notes came among the first 5.

## How to get to it (user POV)

- Claude Code: the UserPromptSubmit hook runs `wong hook user-prompt-submit` with `{"session_id","cwd","prompt",…}` on stdin and adds `hookSpecificOutput.additionalContext` to the agent's context. Codex runs the same with `--agent codex`; Cursor's `beforeSubmitPrompt` runs it with `--agent cursor` and reads `additional_context` (`{}` when there is nothing). OpenCode has no such hook in wong's plugin.
- `wong eval cases.yaml`, or `wong eval` alone with the cases in `~/.config/wong/brain-eval.yaml`.

## Driving it with wong-trial

Preconditions: a seeded trial. No server is needed.

- **A message on a note's topic.** `$S hook user-prompt-submit "$($S payload user-prompt-submit)"` (the default message is `retrying a failed charge charges the customer twice`). Exit 0; stdout is `{"hookSpecificOutput":{"additionalContext":"wong: notes of the brain's project \"acme\" that may bear on this message; read the ones that do before you answer:\n- stripe-retries (~/.wong/projects/acme/stripe-retries.md), a pitfall: Retrying a failed charge without the idempotency key charges twice","hookEventName":"UserPromptSubmit"}}`.
- **The same again.** Repeat it: empty stdout, the note was already shown in `trial-1`.
- **A message naming a file.** `WONG_TRIAL_SESSION=trial-2 $S hook user-prompt-submit "$(WONG_TRIAL_SESSION=trial-2 $S payload user-prompt-submit 'app/billing/webhooks.py breaks')"`: `billing-webhooks` and `stripe-retries`.
- **An unrelated message.** `WONG_TRIAL_SESSION=trial-3 $S hook user-prompt-submit "$(WONG_TRIAL_SESSION=trial-3 $S payload user-prompt-submit 'how do I center a div with css?')"`: empty stdout, exit 0.
- **Eval.** Write a cases file outside the repo (`shelf: acme`, `cases:` with `text:` and `want: [stripe-retries]`) and run `$S wong eval <file>`: a line per case and the `total:` line.

## Gotchas

- The message's words have to share enough with a note to score 6: a vague message such as `billing webhooks in stripe` may bring nothing on the three-note seed.
- The payload helper takes the message as its second argument and escapes `"` and `\` only; write the JSON by hand for anything else.
- The shown notes are kept in `.wong/.wong/shown/<session_id>`: use a new `WONG_TRIAL_SESSION` for a fresh session.
- `wong eval` prints names only, not scores; `wanted …; came …` lists the first 5 found when a wanted note missed.
