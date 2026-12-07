# Sync with the server

A machine connects to a wong server with a token of its own, then pushes its brain up and pulls the server's changes down.

## Sub-features

- `token` creates a machine's token on the server with `wong serve --new-token <name>`.
- `remote` connects the machine with that token on stdin.
- `push` sends the brain's changes; `pull` brings the server's.
- `tasks` lists the server's open tasks for this brain.

## How to get to it (user POV)

- On the server: `wong serve --db <file> --new-token laptop`, then `wong serve --db <file> --addr <addr>`.
- On the machine: `wong remote <url> < token.txt`, `wong push`, `wong pull`, `wong sync`, `wong tasks`.

## Driving it with wong-trial

Preconditions: a seeded trial and port 8788 free.

- **Serve and connect.** `$S serve`. The server log says `msg=serving db=/tmp/wong-trial.db … addr=127.0.0.1:8788`; then `server set in <run>/home/.config/wong/remote.yaml`, `pushed: 5` and `0 open tasks`.
- **Doctor.** `$S doctor` shows `ok` on the server's pid, port, `/login` and token.
- **Change on the server, pull on the machine.** `PANEL_EDIT=projects/acme/stripe-retries.md PANEL_APPEND="Edited in the dashboard." $S panel /notes/projects/acme/stripe-retries.md` (see [dashboard](./dashboard.md)), then, from the acme-api repo, `$S wong pull`: `pulled: 1 updated, 0 deleted`, and `$S wong note show stripe-retries` ends with `Edited in the dashboard.`
- **Change on the machine, see it on the server.** Write a note with `$S wong note write …`, `$S wong push`, then `$S panel /` shows it in the library.

## Gotchas

- `pushed: 5` counts the three notes and the two `MEMORY.md` files.
- `wong remote` with plain http works only for an address on the local network; the trial's `127.0.0.1` is.
- The trial database is fixed at `/tmp/wong-trial.db`: two trials at once would share it, so the helper refuses a second `init`.
