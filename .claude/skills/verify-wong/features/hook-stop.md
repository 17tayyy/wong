# Asked to save

When a session of a linked repo did work and saved no note, wong asks the agent at the end of a turn, once a session, to save at most 3 notes: pitfalls, decisions and preferences. Work is a commit in the session's checkout or 5 files edited with the agent's tools since the session began. "Nothing to save" is a valid answer.

## Sub-features

- `work` asks after a commit, or after 5 files edited with Edit or Write.
- `saved` is silent once a note of the project or of `me/` says something new since the session's start, or the session wrote one in another project, by a tool or by `wong note write`.
- `upkeep` still asks after `wong note verify`, or a change of a note's sources or tags.
- `once` is silent on every turn after the request, and while `stop_hook_active` is true.
- `alone` is silent in `claude -p` and the Agent SDK, by `CLAUDE_CODE_SESSION_ATTENDED` and `CLAUDE_CODE_ENTRYPOINT`.
- `off` is silent with `save: {ask: false}` in `~/.config/wong/config.yaml`.

## How to get to it (user POV)

- Claude Code: the Stop hook runs `wong hook stop` at the end of each turn; the request arrives as `hookSpecificOutput.additionalContext` and the agent goes on. Codex gets `{"decision":"block","reason":…}` with `--agent codex`, and Cursor `{"followup_message":…}` with `--agent cursor`. OpenCode has no such hook.

## Driving it with wong-trial

Preconditions: a seeded trial. No server is needed. An agent that drives the trial has `CLAUDE_CODE_SESSION_ATTENDED=0` in its environment, so export the values of a person's session first: `export CLAUDE_CODE_ENTRYPOINT=cli CLAUDE_CODE_SESSION_ATTENDED=1`.

- **No work.** `$S hook session-start`, then `$S hook stop`: empty stdout.
- **Work.** Commit in `<run>/home/code/acme-api` (`git -c user.name=trial -c user.email=trial@example.com commit --allow-empty -m work`), then `$S hook stop`: the request, with `wong note write --to acme`.
- **The next turn.** `$S hook stop` again: empty stdout.
- **A note saved.** With `WONG_TRIAL_SESSION=trial-2` on `payload` and `hook`: session-start, a commit, `$S wong note write …`, then stop: empty stdout.
- **Only upkeep.** With a new `WONG_TRIAL_SESSION`: session-start, a commit, `$S wong note verify stripe-retries`, then stop: the request.
- **Turned off.** With `WONG_TRIAL_SESSION=trial-3`: session-start, a commit, `save: {ask: false}` in `<run>/home/.config/wong/config.yaml`, then stop: empty stdout. Delete the file and stop again: the request.
- **A real session.** Put a `wong` first in PATH that runs `<run>/wong` with `env -u WONG_BRAIN -u XDG_CONFIG_HOME -u CLAUDE_CONFIG_DIR HOME=<run>/home`, and start `claude --plugin-dir plugin --setting-sources project,local --add-dir <run>/home/.wong` in the seeded repo, in a terminal such as tmux and with HOME set to `<run>/home`, so that `~/.wong` is the trial's for the agent too. Ask for a change with a reason the code will not show, and a commit. The note it saves is in `$S brain`.

## Gotchas

- `claude -p` is never asked, so a real session needs a terminal.
- A commit in the same second the session began does not count: wait one before committing in a script.
- What each session did is kept in `.wong/.wong/work/<session_id>`, and what each note said as the last session began in `.wong/.wong/said.json`: use a new `WONG_TRIAL_SESSION` for a fresh session, and its session-start first.
- A note written by hand or by another trial session in `me/` or `projects/acme/` after the start counts as saved.
