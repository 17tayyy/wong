# Notes read

When a session ends, wong sends the server the notes of the brain its agent read, by path, how each reached it and when, never what was said. The server keeps them per brain, orders each shelf's `MEMORY.md` by them (a `## Most read` section after the core), gives back each note's utility, which this machine's search moves notes by, and the dashboard lists the most read notes under the library's `Most read` view. On an end-to-end encrypted brain the reads never reach the server: they go to the store of the decrypted copy on this machine (`.wong/.wong/local.db`), whose `wong open` server orders the indexes and shows them.

## Sub-features

- `send` session-end sends the reads of every session still unsent, then forgets the ended session's.
- `keep` the server keeps the reads of each brain, but those of notes with `visibility: local`.
- `index` the shelf's `MEMORY.md` gains `## Most read`, the most read first; `wong pull` brings it down.
- `utility` session-end keeps the server's utilities in `.wong/.wong/utility.json`; the search moves notes by them.
- `panel` the library's `Most read` view (`/?show=read`) lists the notes read, the most first, with their reads and when they were last read.
- `sealed` on a sealed brain the cloud hears neither paths nor names of notes; the reads land in the copy's store on this machine.

## How to get to it (user POV)

- In Claude Code, the agent reads a note of the brain (`Read` on `~/.wong/projects/<id>/<note>.md`, or the MCP's `read_note`): the PreToolUse hook notes it. When the session ends, the SessionEnd hook sends it.
- In the dashboard, Library → `Most read`.

## Driving it with wong-trial

Preconditions: `$S init`, `$S seed`, `$S serve`, and `$S doctor` with no `FAIL`. `B=$(cat /tmp/wong-trial.run)/home/.wong`.

- **Two sessions read notes.** `WONG_TRIAL_SESSION=r1 $S hook pre-tool-use "$(WONG_TRIAL_SESSION=r1 $S payload pre-tool-use Read $B/projects/acme/stripe-retries.md)"`, the same with `$B/projects/acme/billing-webhooks.md`, then with `WONG_TRIAL_SESSION=r2` read `stripe-retries.md` again. `$S brain` shows `.wong/.wong/reads/r1` and `r2` with one JSON line per note read.
- **End them.** `WONG_TRIAL_SESSION=r1 $S hook session-end "$(WONG_TRIAL_SESSION=r1 $S payload session-end)"`, the same for `r2`: exit 0, empty stdout and stderr. `$S brain` no longer lists `reads/r1` or `r2`, and `utility.json` has `"weight":0.2` with `stripe-retries` above `billing-webhooks`.
- **The index.** `$S wong pull` from the acme-api repo: `pulled: 1 updated`; `projects/acme/MEMORY.md` ends its core with `## Most read`, `- stripe-retries …` then `- billing-webhooks …`.
- **The panel.** `$S panel /?show=read`: the `Most read` tab is current, acme lists `stripe-retries` with `2` reads above `billing-webhooks` with `1`.
- **Sealed.** After the steps above, `$S wong keys seal --yes` from the acme-api repo (it writes the recovery code to a file; do not read it), then two more sessions with new ids. The server's database keeps no read, those it had in the clear included: `python3 -c "import sqlite3;print(sqlite3.connect('file:/tmp/wong-trial.db?mode=ro',uri=True).execute('select count(*) from reads').fetchall())"` is `[(0,)]`, and `grep -ac stripe-retries /tmp/wong-trial.db /tmp/wong-trial.db-wal` is `0`; the same query on `$B/.wong/local.db` lists the new reads. `$S wong open` serves the copy whose library shows them under `Most read`.

## Gotchas

- A note is counted once per session, however many times it is read.
- The machine may lack `sqlite3`; Python's `sqlite3` module reads the databases, opened read-only.
- Sealing a brain deletes the reads its server kept in the clear, with its files.
- The server rewrites `MEMORY.md` as the machine `wong`, after the session's own push: another machine that changed the same index before pulling gets a conflict to resolve as any other.
- Reads of notes with `visibility: local` never leave the machine on a brain in the clear either.
- A server too old to keep reads answers 404; the hook drops them without an error.
