---
name: verify-wong
description: Drive wong the way a person does and capture proof — the CLI in a throwaway HOME, `wong serve` on 127.0.0.1:8788 with its dashboard in Chromium, and `wong hook <event> --agent claude` fed the JSON Claude Code sends. Use it to show that a change to wong works in a real session, beyond `go test`.
---

# Verify wong

wong has three surfaces a person touches, and this skill drives all three from the current checkout:

- **CLI**: `wong note`, `wong check`, `wong link`, `wong push`… run with a throwaway HOME, never the user's.
- **Server and dashboard**: `wong serve` on `127.0.0.1:8788` with `--db /tmp/wong-trial.db`, signed in with a token in headless Chromium (Playwright), with screenshots.
- **Hooks**: what Claude Code runs at each event, `wong hook <event> --agent claude`, with Claude Code's JSON on stdin; its stdout is what the agent would see.

Everything goes through one helper, `scripts/wong-trial`, which isolates every call, numbers and records each step and keeps the evidence.

## Never touch

- `~/.wong`, `~/.config/wong`, `~/.claude`: every wong call runs as `env -u WONG_BRAIN -u XDG_CONFIG_HOME -u CLAUDE_CONFIG_DIR HOME=<run>/home wong …`. Never run the trial binary, or an installed `wong`, without that.
- The server on port 8787, which is the user's own, and wong cloud. The trial server is on 8788 only, bound to 127.0.0.1.
- wong's code: this skill tries it, it does not change it.

One trial at a time: the database path is fixed (`/tmp/wong-trial.db`) and so is the port. `init` refuses while a trial is set up, and `serve` refuses when anything else holds 8788.

## Launch

From the repository root (the helper finds it with git):

```sh
S=.claude/skills/verify-wong/scripts/wong-trial
$S init     # go build ./cmd/wong into /tmp/wong-trial.XXXXXX/wong, with an empty HOME next to it; prints the commit and version
$S seed     # repo ~/code/acme-api linked to project acme, three notes, wong check
$S serve    # tokens laptop and browser, wong serve on 127.0.0.1:8788, wong remote + push + tasks
```

`/tmp/wong-trial.run` holds the run folder, so every later call (each in its own shell) finds the same trial. Ready means: `serve` came back with `pushed: 5` and `0 open tasks`, and `doctor` is all `ok`. A CLI-only or hooks-only trial can stop after `seed`: no server is needed for `note`, `check`, `link` or the hooks (session-start then just skips the pull).

The seed, in the throwaway HOME:

| What | Where |
| --- | --- |
| Git repo `acme-api` with `app/billing/webhooks.py`, linked with `wong link --project acme` | `<run>/home/code/acme-api` |
| `use-uv`, a global preference | `me/use-uv.md` |
| `stripe-retries`, a pitfall citing `file:acme-api/app/billing/webhooks.py`, tag `billing` | `projects/acme/stripe-retries.md` |
| `billing-webhooks`, a reference citing the same file and linking `[[stripe-retries]]` | `projects/acme/billing-webhooks.md` |

## Doctor

```sh
$S doctor
```

Read-only. Checks the binary and its version, the brain in the throwaway HOME, which of `WONG_BRAIN`, `XDG_CONFIG_HOME`, `CLAUDE_CONFIG_DIR` the shell has set (the helper unsets them for wong either way), that the server's pid is the one this trial started with `--db /tmp/wong-trial.db --addr 127.0.0.1:8788`, that it owns the port, answers `/login`, that the HOME syncs with it and that its token works. Run it first whenever something looks off; anything `FAIL` means clean up and start again rather than drive a half-broken trial.

## Drive

**CLI.** `$S wong <args>…` runs the trial's wong isolated, in the current directory, with stdin passed through. Run it from the seeded repo when the command depends on it:

```sh
cd "$(cat /tmp/wong-trial.run)/home/code/acme-api"
$S wong note search billing
echo "Body." | $S wong note write --to acme --name deploy-steps --description "How acme-api deploys" --kind reference
```

**Hooks.** `$S payload <event> [tool] [file]` prints the JSON Claude Code sends; `$S hook <event> [json]` pipes it, from the JSON's `cwd`, to `wong hook <event> --agent claude`:

```sh
$S hook session-start                                    # source "startup", cwd the acme-api repo
$S hook pre-tool-use "$($S payload pre-tool-use Read app/billing/webhooks.py)"
$S hook pre-tool-use "$($S payload pre-tool-use Edit app/billing/webhooks.py)"
$S hook post-tool-use "$($S payload post-tool-use Write <run>/home/.wong/projects/acme/new-note.md)"
$S hook user-prompt-submit "$($S payload user-prompt-submit 'retrying a failed charge charges the customer twice')"
CLAUDE_CODE_ENTRYPOINT=cli CLAUDE_CODE_SESSION_ATTENDED=1 $S hook stop    # silent without both when an agent drives the trial
```

Write any other JSON by hand to try a field the payloads lack (`tool_input.command` for Bash…); the shape wong reads is `hook.Input` in `memory/hook/hook.go`. The payloads use `session_id` `trial-1`; wong shows each note once per session, so set `WONG_TRIAL_SESSION=<new id>` on both `payload` and `hook` for a fresh one. session-start prints plain text, pre-tool-use, post-tool-use, user-prompt-submit and stop print `{"hookSpecificOutput":{"additionalContext":…}}` or nothing.

**Dashboard.** `$S panel [path]…` signs in at `/login` with the `browser` token (label `Token`, button `Sign in`), then for each path saves a full-page screenshot and an ARIA snapshot. Without paths it captures `/`, `/notes/projects/acme/stripe-retries.md` and `/graph`. `PANEL_THEME=dark` and `PANEL_WIDTH=390` capture the dark theme and a phone width. Each run is numbered (`p01`, `p02`…) in the file names, so a second capture of the same page never overwrites the first; `PANEL_TAG=before|after` adds a label too. `PANEL_EDIT=<note path> PANEL_APPEND="<line>"` edits that note first, as a person does: `Markdown` view, the textbox `The note file, frontmatter and body`, Ctrl+S, then the `Saved` status and the `Page` view. It needs `npx` and Playwright's Chromium (`PLAYWRIGHT_VERSION`, default 1.64.1, whose browser is in `~/.cache/ms-playwright`; with another version, `npx -y playwright@<version> install chromium` first). It exits 1 on a failed sign-in or any HTTP status ≥ 400, and prints the page's console errors.

**State.** `$S brain` lists the brain's files and dumps wong's own state in `.wong/.wong/*.json`, to prove what a hook or a command left behind.

The feature map in [`features/`](features/README.md) has the recipes per feature. Read its README before driving.

## Evidence

Everything lands in `$KAMAR_EVIDENCE`, or `/tmp/wong-trial-evidence` without it, and stays after cleanup:

- `NN-<step>.txt`: for every wong call, the full isolated command, the cwd, the stdin, stdout, stderr and exit code, numbered in the order they ran. Tokens are replaced with `wong_<token>`.
- `NN-doctor.txt`: what `doctor` checked and found.
- `panel-pNN[-tag]-<theme>[-width]-N-<path>.png` and `.aria.txt`, the login and the edit steps likewise, and `panel.txt` with each run's settings, the HTTP status and `<h1>` of each page.
- `serve-log`, `serve-final.log`: the server's log.
- `log.md`: one line per step, pointing at its file.

Proof standards:

- Go through the user's path: the CLI command, the hook with Claude Code's JSON, the dashboard in the browser. Never call Go functions or write the brain's files by hand to set up what is being proved.
- Capture the action and the result: the command or hook input with its output, and the page before and after an action in the dashboard.
- Check side effects next to the output: `$S brain` for the files and state wong wrote, `$S wong pull`/`push` or the dashboard for what reached the server.
- Before and after: to show a change works, run the same step on `main`'s binary (a worktree of `main` and `init` from there) and on the change's, and keep both outputs.

## Cleanup

```sh
$S cleanup
```

Stops the server only if its pid is still the one this trial started with this db and address, then deletes the run folder (binary, HOME, tokens), `/tmp/wong-trial.db` with its `.cloud-key`, `.oauth-key` and `.links.json`, and `/tmp/wong-trial.run`. It never kills by name and never touches the evidence. Run it after every failed attempt too, before the next `init`.

## Helpers

- `scripts/wong-trial`: the helper above; `$S` alone prints its usage.
- `scripts/panel.mjs`: the Playwright script `$S panel` runs; not meant to be called directly.
