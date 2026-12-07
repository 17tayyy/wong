# Session start

When a Claude Code session starts in a repo linked to a project, wong tells the agent which project of the brain is its memory, lists the global preferences, how to write a note, the tags in use, and any outdated notes or work left for a deploy.

## Sub-features

- `project` names the project the cwd's repo belongs to and its folder in the brain.
- `preferences` lists the global notes of `me/`.
- `note-format` explains the frontmatter a note carries, with `scope: project:<id>`.
- `tags` lists the tags in use with their counts.
- `findings` lists notes that contradict their sources, or that leave work for a deploy that happened.
- `pull` pulls from the server first, when one is set.

## How to get to it (user POV)

- Start Claude Code (`claude`) in a linked repo: its SessionStart hook runs `wong hook session-start --agent claude` with the session's JSON on stdin.

## Driving it with wong-trial

Preconditions: a seeded trial; with `$S serve` too, to cover the pull.

- **Start.** `$S hook session-start`. Input `{"session_id":"trial-1","transcript_path":…,"cwd":"<run>/home/code/acme-api","hook_event_name":"SessionStart","source":"startup"}`. Exit 0; stdout starts with `wong: this session's memory is the brain's project "acme" (~/.wong/projects/acme).`, lists `use-uv — Use uv for Python, never pip` and ends with `Tags in use in the brain; … billing (2).`
- **Side effect.** `$S brain` lists `.wong/.wong/shown/trial-1` and `.wong/.wong/sync.json`.
- **Outside a linked repo.** `$S hook session-start "$($S payload session-start | sed 's#/code/acme-api#/code#')"`: empty stdout, exit 0, since the seed links no global memory (`wong link --global`).
- **With a finding.** Delete and commit `app/billing/webhooks.py` in the acme-api repo, then `WONG_TRIAL_SESSION=trial-2 $S hook session-start`: it adds `wong check: 2 findings say notes of this project's memory contradict their sources …` and lists both acme notes with `acme-api/app/billing/webhooks.py deleted or moved in <sha>`. `git revert HEAD` there brings the file back.

## Gotchas

- The hook never fails the session: errors go to stderr with exit 0, so read the recorded stderr too.
- Without `$S serve`, there is no server and no pull; the output is otherwise the same.
- The same `session_id` twice: wong remembers what it showed in `shown/<session_id>`; use a new id to see a fresh start.
