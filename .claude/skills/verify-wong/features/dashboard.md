# Dashboard

The server serves a dashboard at its own address: sign in with a token, then browse the brain's notes by shelf, open a note with its tags, kind, status and sources, and see the brain as a graph.

## Sub-features

- `login` signs in at `/login` with a token, and refuses an unknown one.
- `library` lists the shelves (`me`, `acme`) with their notes, at `/`.
- `note` shows a note at `/notes/<path>`: title, description, Tags, Kind, Status, Verified, Sources, Scope, File and body.
- `edit` changes a note in place in its `Markdown` view; Ctrl+S or leaving the textbox saves it as a new version signed by the browser's machine.
- `graph` draws the notes and tags at `/graph`.
- `machines` lists the machines with a token in the sidebar's `Machines` list.

## How to get to it (user POV)

- Open the server's address in a browser, type a token in `Token`, choose `Sign in`.
- From a connected machine, `wong open` opens it signed in (not driven here: it opens the user's real browser).

## Driving it with wong-trial

Preconditions: `$S serve` ran, `$S doctor` is all `ok`.

- **Sign in and capture.** `$S panel`. `panel.txt` says `signed in: http://127.0.0.1:8788/` and, per page, `HTTP 200` with its `<h1>`: `Library`, `stripe-retries`, `Graph`.
- **Library.** `panel-light-1-library.png` shows the shelves `me 1` and `acme 2`; its ARIA snapshot has `link "Library 3"` and the `Machines` list with `browser` and `laptop`.
- **A note.** `panel-light-2-notes-projects-acme-stripe-retries-md.png` shows `stripe-retries` with `#billing`, `pitfall` and the source `file:acme-api/app/billing/webhooks.py`.
- **Edit a note.** `PANEL_TAG=before $S panel /notes/projects/acme/stripe-retries.md`, then `PANEL_TAG=after PANEL_EDIT=projects/acme/stripe-retries.md PANEL_APPEND="Edited in the dashboard." $S panel /notes/projects/acme/stripe-retries.md`. The script opens the note, chooses `Markdown` in the `View` navigation, appends the line in the textbox `The note file, frontmatter and body`, presses Ctrl+S and waits for the banner status `Saved`. `panel.txt` says `status "Saved"` and `the new line is shown`; `panel-pNN-after-light-edit-3-…-page.png` shows the line in the note's body.
- **Other pages or themes.** `$S panel /corrections /history /week` or `PANEL_THEME=dark $S panel`, `PANEL_WIDTH=390 $S panel`.
- **Bad token.** Not in `panel.mjs` yet: add a step that fills `Token` with `wong_wrong` and expects an alert saying the token is not one this server knows.

## Gotchas

- Every page but `/login` redirects to `/login?next=…` without a session; a capture of the login page in place of the one asked for means the sign-in failed.
- The note URL is the brain path with `.md`: `/notes/projects/acme/stripe-retries.md`.
- `/edit/<path>` only redirects to the `Markdown` view; there is no separate editor page or `Save` button with JavaScript on.
- `panel.mjs` needs the Playwright version whose Chromium is installed; `PLAYWRIGHT_VERSION` picks it.
