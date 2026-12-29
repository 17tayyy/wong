<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/logo-dark.svg">
    <img src=".github/assets/logo-light.svg" width="72" height="72" alt="">
  </picture>
</p>

<h1 align="center">wong</h1>

<p align="center">
  <strong>An external brain for coding agents.</strong><br>
  Memory, preferences and skills on your own server, with a copy on every machine,<br>
  and every note checked against the code, commits and issues it cites.
</p>

<p align="center">
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-Apache--2.0-2a78d6" alt="License: Apache-2.0"></a>
  <img src="https://img.shields.io/badge/go-1.27-00ADD8?logo=go&logoColor=white" alt="Go 1.27">
  <img src="https://img.shields.io/badge/Claude_Code-plugin-eb6834" alt="Claude Code plugin">
  <img src="https://img.shields.io/badge/MCP-server-1baf7a" alt="MCP server">
</p>

<p align="center">
  <a href="#install">Install</a> ·
  <a href="#why">Why</a> ·
  <a href="#how-it-works">How it works</a> ·
  <a href="#the-server">Server</a> ·
  <a href="#obsidian">Obsidian</a> ·
  <a href="#commands">Commands</a>
</p>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/graph-dark.png">
  <img src=".github/assets/graph-light.png" alt="The wong dashboard showing a brain as a graph: notes grouped and coloured by project, joined by curved links, and outdated notes ringed in red and yellow">
</picture>

## Install

wong has two parts: the **server**, which keeps the brain and its history, and **wong on
each machine**, which keeps a copy that Claude Code reads and writes. The server starts
empty, and the first machine you connect fills it with its memory.

### 1. Start the server

On any machine your others can reach:

```sh
docker run -d --name wong --restart unless-stopped -p 8787:8787 -v wong:/data ghcr.io/17tayyy/wong
docker exec wong /wong serve --new-token browser    # signs you in to the dashboard
```

Open the server's address in a browser and sign in with that token. Machines are let in
from there.

<details>
<summary>With Docker Compose, or without Docker</summary>

```yaml
# compose.yaml
services:
  wong:
    image: ghcr.io/17tayyy/wong:latest
    container_name: wong
    restart: unless-stopped
    ports: ["8787:8787"]
    volumes: ["wong-data:/data"]
volumes:
  wong-data:
```

Without Docker, download the binary for your platform from the
[releases](https://github.com/17tayyy/wong/releases) and run
`wong serve --db /var/lib/wong/wong.db` under systemd or any supervisor.

</details>

### 2. Connect each machine

On macOS or Linux, one line:

```sh
curl -fsSL https://wong.bytay.dev/install.sh | sh
```

The script installs wong and runs `wong setup`, which asks where to sync the brain: with
wong cloud, `https://wong-app.bytay.dev`, if you were invited to it, with your own server,
whose address it asks next, or nowhere. With a server, it shows a code. Enter it on the
dashboard's **Connect a machine** page, and the machine gets a token of its own. Then
`wong setup`:

1. Pulls the brain from the server.
2. Imports this machine's Claude Code memory and pushes it.
3. Points Claude Code at the brain: every repo to its project, every other folder to
   `me/`.
4. Sets wong up for the [agents](#agents) on the machine: Claude Code, Codex, Cursor and
   OpenCode.

On the first machine your memory goes up to the empty server. On the others the brain
comes down, and their own memory is added. From then on, wong pulls when a session starts
and pushes when it ends.

`wong setup <url>` skips the question. So does the script, given the address after
`sh -s --`, as in `curl -fsSL https://wong.bytay.dev/install.sh | sh -s -- http://wong.lan:8787`.

Your coding agent can do all of this: ask it to set wong up following
[wong.bytay.dev/llms.txt](https://wong.bytay.dev/llms.txt). Without a terminal, `wong setup`
prints the page and the code for you to approve the machine and waits, and keeps the
recovery code in `~/wong-recovery-code.txt`, which only you can read, instead of printing
it, so the agent never sees it.

<details>
<summary>Windows, and how memory is grouped into projects</summary>

On Windows, download `wong-windows-amd64.exe` from the
[releases](https://github.com/17tayyy/wong/releases), save it as `wong.exe` in a folder
on your PATH, and run `wong setup`.

Repos that share a parent folder become one project (`~/acme/*` becomes `acme`). A
folder of unrelated repos such as `~/code` is the exception: each repo there is its own
project. `wong import --dry-run` shows the grouping first, and `wong setup --map PATH=ID`
changes it. wong never changes your notes in `~/.claude`; setup only points Claude Code's
settings at the brain, and `wong link --all --remove` and `wong link --global --remove` undo
that.

</details>

### Without a server

To try wong on a single machine, answer that the brain stays on it when `wong setup` asks.
Running `wong setup` again connects that machine to a server later. Without one, the
brain, the checks, the notes on each file and `wong precheck` all work; the dashboard
(`wong open`), `wong tasks`, `wong keys` and `wong mcp` need a server.

## Why

Claude Code keeps its memory in one folder per path, and that memory rots:

- **It is split.** A product made of several repos ends up with several memories. What
  the agent learned in one repo, the next one never sees, and your other machine has
  nothing.
- **It goes stale.** Notes copy state that lives somewhere else ("not deployed yet",
  "ENG-15 is in progress"). A month later they swear an issue is open that closed weeks
  ago, or cite a file that moved.
- **It is scattered.** Skills end up in `~/.claude/skills`, `~/.agents/skills` and every
  repo.

Syncing `~/.claude` with git fixes the first point and none of the others. wong keeps the
memory true: each note says what it relies on, wong checks it, and the agents that work on
the project fix what went stale.

The name comes from Wong, the librarian of Kamar-Taj.

## How it works

```mermaid
flowchart LR
  subgraph machine ["Each machine"]
    agent["Claude Code · Codex<br>Cursor · OpenCode"] <--> brain[("~/.wong<br>markdown notes")]
  end
  brain <-->|"pull · push"| server["wong serve<br>SQLite · dashboard"]
  server <-->|"MCP"| others["claude.ai · ChatGPT<br>other agents"]
  github["GitHub"] -->|"webhooks · app"| server
  linear["Linear"] -->|"webhooks · OAuth"| server
```

- **One brain.** It is a folder of markdown notes. `me/` holds what applies everywhere,
  and `projects/<id>/` holds each project, shared by all of its repos. Claude Code reads
  and writes it directly, and you can always export it as plain markdown.
- **Checked against its sources.** `wong check` finds notes that:
  - cite a file that was deleted;
  - call an issue open that is closed;
  - cite a commit that is on no remote branch;
  - link to a note that does not exist;
  - leave work for a deploy that has already happened;
  - hold [hidden text or orders to the agent](#notes-that-carry-orders).
- **Kept by the agents.** The hooks bring the outdated notes into each session, and the
  agent fixes them with the `maintain-brain` skill. The server never calls a model. The only
  command that does is [`wong librarian`](#the-librarian), with your own Claude Code and when
  you run it.
- **There when it matters.** When you send a message, the agent gets the project's notes
  on what it is about, each once a session. When it opens a file, it sees the notes that
  cite that file or apply to it: pitfalls first, and marked when they look outdated. When
  it saves a note, wong tells it what the note is missing. Before a commit, `wong
  precheck` warns about the pitfalls noted on the files it touches.
- **Asks for what was learned.** When a session has done work and saved no note, wong asks
  the agent, [once](#saving-what-a-session-learned), to save the pitfalls, decisions and
  preferences worth keeping.
- **Learns what serves.** wong counts the notes each session reads. The search moves the
  most useful up, and the brain's `MEMORY.md` files list the most read after the core.
- **Your server.** `wong serve` is a single binary with SQLite, or a Docker image. It
  syncs your machines and keeps every version of every note. It also turns GitHub and Linear
  events into tasks, serves a dashboard and speaks MCP.
- **Sealed if you want.** With end-to-end encryption the server keeps only what it cannot
  read, and the key lives on your machines.

## Agents

wong works the same way in each of these agents. `wong setup` sets up the ones it finds on
the machine:

| Agent | What wong installs |
| --- | --- |
| Claude Code | The wong plugin: its hooks and the `maintain-brain` skill |
| Codex | The wong plugin, and write access to the brain from Codex's sandbox |
| Cursor | wong's hooks in `~/.cursor/hooks.json` and the skill in `~/.cursor/skills` |
| OpenCode | A plugin in `~/.config/opencode/plugins`, for OpenCode 1 and 2, and the skill |

Each one calls `wong hook` when a session starts, with each message of the user, before it
reads or edits a file, after it writes a note, when it finishes a turn and when the session
ends. A message brings the notes of the project that have to do with it, once per session.
OpenCode can only add to a tool's result, so there the notes on a file come right after it
reads it, a message brings none, its session ends with each turn and wong never
[asks it to save](#saving-what-a-session-learned): it has no hook that keeps the agent going
at the end of a turn. Codex runs no hook until you trust wong's in Codex with `/hooks`. Other agents
reach the brain over [MCP](#mcp).

## What the agent sees

When a session starts in a repo of the `acme` project:

```text
wong: this session's memory is the brain's project "acme" (~/.wong/projects/acme).

Global preferences from the brain; the notes are in ~/.wong/me, read one when it applies:
- [use-uv](use-uv.md) — Use uv for Python, never pip
- [no-commit-trailers](no-commit-trailers.md) — Commits carry no Co-Authored-By or other trailers

wong: notes of this project leave work for a deploy that has happened. Tell the user
about it before you start on their request:
- projects/acme/run-backfill-after-release.md: acme-api released v1.2.0 on 2026-10-20:
  tell the user what this note leaves for the release, do your part, then update the note

wong check: 1 finding says notes of this project's memory contradict their sources. When
you have finished what the user asked, fix them with the wong:maintain-brain skill:
- projects/acme/old-invoice-pdf.md: app/billing/pdf.py deleted or moved in c5fadf0 on
  2026-10-05, after the note was last updated on 2026-09-15
```

When you ask about a charge that went through twice:

```text
wong: notes of the brain's project "acme" that may bear on this message; read the ones
that do before you answer:
- stripe-retries (~/.wong/projects/acme/stripe-retries.md), a pitfall: Retrying a failed
  charge without the idempotency key charges twice
```

A message on nothing the brain holds brings nothing, and a note comes once per session.

When it is about to edit `app/billing/webhooks.py`:

```text
wong: notes of the brain's project "acme" cite app/billing/webhooks.py or its folder, or
apply to it. Read the ones that bear on what you are about to do:
- stripe-retries (~/.wong/projects/acme/stripe-retries.md), a pitfall: Retrying a failed
  charge without the idempotency key charges twice
- billing-webhooks (~/.wong/projects/acme/billing-webhooks.md): Stripe webhooks are
  handled in app/billing/webhooks.py
  - it contradicts its sources: acme-api/app/billing/events.py deleted or moved in
    c5fadf0 on 2026-10-05, after the note was last updated on 2026-09-15
- webhooks-on-sqs (~/.wong/projects/acme/webhooks-on-sqs.md), superseded by
  billing-webhooks: Webhooks went through SQS
```

When it saves a note the quick way, the way Claude Code writes memory:

```text
wong: projects/acme/stripe-retries.md is saved, but needs this so wong can check it.
Fix it now, in one edit:
- add `kind`: preference, project, person, client, decision, reference or pitfall
- set `scope: project:acme`
- add a few `tags` for what it is about, reusing those in use: deploy, oncall, billing, …
- projects/acme/billing-webhooks.md (Stripe webhooks are handled in
  app/billing/webhooks.py) seems to cover the same subject: if it does, add what is new
  to it and delete this one
- declare what it cites in `sources`, so wong notices when it changes: linear:ENG-15,
  file:acme-api/app/billing/webhooks.py
```

When it finishes a turn, after a commit and with no note saved, once a session:

```text
wong: this session has done work and saved no note in the brain. Before you finish, look
back for what it learned that the code and its history do not say: a pitfall (what was
tried and failed, or what is fragile), a decision and why, or what the user prefers or
corrected. Save what is worth it, at most 3 notes: […] Nothing to save is a valid answer.
```

### Saving what a session learned

wong asks at the end of a turn, once a session, when all of this holds:

- The session is in a repo linked to a project, and since it began there is a new commit in
  that checkout, or the agent edited at least 5 files of linked repos with its edit tools.
  Files changed by a shell command are not counted.
- No note says anything new since then, whether the agent wrote it with its tools or with
  `wong note write`. Upkeep does not count: `wong note verify`, or a change of a note's
  sources or tags. wong looks at the brain's files, so a note of the project or of `me/`
  that another session wrote in the meantime does count. In Cursor, a note that `wong note
  write` saves in another project does not, since wong cannot tell which session ran it.
- A person is there. `claude -p`, the Agent SDK, `codex exec` and Cursor's background agents
  are never asked. Cursor does not tell wong when its CLI runs without a person, so there it
  may ask.

It works in Claude Code and Codex. In Cursor it has been tried with the part of its CLI
that runs the hooks, but not yet in a whole session. For this, the machine keeps when each
session began and the paths of the files it edited, until 30 days after the session's last
change, and a hash of what each note says, all in the brain's `.wong` folder, which never
syncs. To turn it off on a machine, in `~/.config/wong/config.yaml` or the file in
`WONG_CONFIG`:

```yaml
save:
  ask: false
```

## Notes

A note is Claude Code's memory format plus a few fields:

```yaml
---
name: move-billing-to-stripe
description: Decided 2026-09-02 to move billing to Stripe; tracked in ENG-15
kind: decision
scope: project:acme
tags: [billing, payments]
sources:
  - linear:ENG-15
  - file:acme-api/app/billing/webhooks.py
verified: 2026-10-27
---

Billing moves to Stripe. Webhooks first, see [[billing-webhooks]].
```

| Field | Meaning |
| --- | --- |
| `kind` | One of `preference`, `project`, `person`, `client`, `decision`, `reference` or `pitfall`: what was tried and failed, or what is fragile, in the files it cites. |
| `scope` | `global`, which lives in `me/`, or `project:<id>`. |
| `tags` | A few tags. wong refuses a new spelling of a tag already in use. |
| `keys` | Words the search should also find the note by: synonyms, error texts, the same in another language. You can write them, and [the librarian](#the-librarian) adds its own. |
| `sources` | What the claims rely on: `linear:<ID>`, `file:<repo>/<path>`, `commit:<repo>@<sha>`, `note:<name>` or a URL. |
| `verified` | When the note was last checked against them, set by `wong note verify`. A cited issue that closes, or a cited file that is deleted, after this date sends the note back to review. |
| `pending` | `release` or `main` when the note leaves work for the next `v*` tag or push to the main branch. Whoever deploys, the user is reminded. |
| `visibility` | `local` to keep the note on this machine. It never goes to the server. |
| `applies_to` | Globs from a repo's root, such as `app/billing/**` or `*.sql`, for a note that holds for every file there. |
| `supersedes` | The names of the notes a newer decision replaces. They stay for their history, come last when shown and say which note replaced them. |

Notes point to their sources instead of copying their state. Write "tracked in ENG-15",
not "ENG-15 is in progress".

A note that is no longer needed goes to the archive with `wong note archive`: out of the
index, the checks and search, until `wong note unarchive` brings it back. Of an archived
note, `wong check` only looks for characters nobody sees and orders to the agent, as told
below. `wong tidy` proposes the notes to archive, the superseded ones among them.

### Notes that carry orders

What a note says reaches every session, and an agent may write one after reading an issue
or an error that someone else wrote. So wong checks each note, and the `MEMORY.md` of each
shelf, before it takes it:

1. **Characters nobody sees**: zero width characters, changes of direction, Unicode tag
   characters and control characters. wong always refuses them, and says which one it is
   and on which line. The joiners that emojis, Persian or Hindi need are fine.
2. **Text that orders the agent** to skip its instructions, to hide something from the user,
   or to send secrets, keys or environment variables out. wong does not save the note, and
   tells the agent why and to tell you.

The check is a fixed list of patterns in English and Spanish, not a model: it stops the
known ways to say it, not every way. A note may talk about these orders. Text between
quotation marks or as code is not taken as an order, but quoting only the address, a path or
a variable in an order to send something to an address does not excuse it. The examples of a
note that names prompt injection, or an attack on the agent, as its subject are not taken as
orders either. A command that sends out your environment or a file of secrets is an order as
code too, except in such an example. In a list, an item that names an injection says nothing
of the next ones, and in a `MEMORY.md` each line is looked at on its own.

It runs when an agent writes a note in the brain's folder, in `wong note write`, over MCP,
in the dashboard, on import, when a note is moved, archived or brought back from the
history, and on a push: on your machine first, and on the server for each file it gets. A
refused note that an agent already wrote in the folder stays there, and does not leave the
machine; if it was moved there by hand, the server keeps the old copy meanwhile. A sealed
brain is only checked on your machines, since the server cannot read it, and `wong keys
seal` waits until the notes the server already holds pass, the ones you moved included.
What a pull brings is not checked again. `wong check` lists the notes, archived ones and
`MEMORY.md` included, already in the brain that would not pass, and changes none.

A [reminder](#reminders) reaches the agent too, so it is checked when it is left and on a
push. When a session starts, one already in the brain that would not pass shows as a warning
with the reason, instead of its text, until it is marked done.

`~/.config/wong/config.yaml`, or the file in `WONG_CONFIG`, sets the second check on each
machine and on the server. A browser that opens a sealed brain follows the server's. The
first check cannot be turned off.

```yaml
injection:
  orders: true            # false turns the second check off, your patterns included
  patterns:               # more patterns to refuse, as Go regular expressions
    - (?i)always approve
```

`wong precheck --install` adds wong to a repo's pre-commit hook: a commit that touches a
file with a pitfall noted on it prints the pitfall, and goes through all the same.

## Reminders

What a session leaves undone, and is neither knowledge for a note nor big enough for a task,
goes in a reminder of its project:

```sh
wong reminder add "Delete the note on the old webhook" --when issue:ENG-15
wong reminder add "See how the trial went" --when 2026-12-17 --for user
wong reminder ls            # what is left to do, and what each one waits for
wong reminder done k7m2xq   # it leaves the lists; the brain keeps who did it and when
```

Without `--when` it is due from the next session on. Otherwise it comes due on a date, at
9:00 in the time zone of the machine it was left on, or when something happens:
`issue:<ref>` closes, done or canceled, in Linear (`ENG-15`) or GitHub
(`acme/acme-api#15`), `release:<repo>` gets its next `v*` tag, or `main:<repo>` gets new
commits on its main branch. The server hears of it by its [webhooks](#webhooks), and each
machine, with or without them, looks at its own clone, as of its last fetch. What the repo
already has when you leave the reminder does not count, even if your clone has yet to fetch
it: `wong reminder add` asks the clone's remote with `git ls-remote`. One left where there is
no clone, as over MCP, starts to count, for the machines, when one that has it first looks at
it. A session that starts in the project shows the ones that are due, for the agent and for the
user, until someone marks them done.

They sync, and are encrypted, with the rest of the brain, as files in `reminders/`, but they
are not notes: no index, search or check brings them. To see whether a GitHub issue closed,
the machine asks GitHub with `GH_TOKEN` or `GITHUB_TOKEN`, or as `gh` is signed in. `wong
reminder add` warns when the machine cannot read the issue, in Linear or GitHub: without
webhooks, the reminder does not come due until one can.

## The librarian

`wong librarian` goes over the notes that are new or changed since its last pass, on your
machine and with your own Claude Code. The server only syncs what it does, like any other
change, so it works the same with a sealed brain, with no server or while yours is away.

```text
$ wong librarian
reading 10 notes for their keys…
drawing the map of projects/acme…
looked at 10 notes, and filled the keys of 9
  keys  projects/acme/stripe-retries.md
  …
  map   projects/acme/MEMORY.md
2 proposals wait for you, 2 of them new: wong librarian --proposals shows them
wong librarian --undo puts it back
```

**What it does by itself** is what does not change what a note says:

- It fills the note's `keys`, beside the ones you wrote, so that the search finds it by words
  it does not hold. The note keeps its date and its `verified`: having keys does not count as
  having been reviewed, and `wong check` goes on finding what it found.
- It draws a map in the `MEMORY.md` of each shelf with five notes or more: its subjects, how
  many notes each one has and what they know, for the agent to know what to search for.

**What it proposes** waits until you decide: to merge two notes that repeat each other, to fix
one that `wong check` finds wrong, and to archive those that nobody wrote, verified or read in
120 days. Each session starts with one line while any waits.

wong proposes to archive nothing until it has counted for 120 days which notes the sessions
read. With a server the count is of all your machines; with no server, or with a sealed brain,
each machine knows only what its own sessions read, and the proposal says so.

```sh
wong librarian --proposals         # each one, with what would change line by line
wong librarian --accept 3fa81c     # do it
wong librarian --discard 3fa81c    # drop it; it does not come back unless its notes change
wong librarian --undo              # put back the last pass, and what you accepted since
```

A merge archives the note it empties, and the merged one counts as old as the older of the
two. When either of them has no `applies_to`, neither does the merged one. The undo leaves
alone the notes that changed after. A note it puts back is not filled again until it changes.

It runs `claude -p`, signed in as you have it, with no tools, MCP servers or hooks, from an
empty folder. wong neither reads nor keeps your credentials, and the pass counts towards your
Claude plan or key. The notes go to Claude as data, never as instructions, and what it answers
is checked before it goes in a note. A pass looks at 20 notes at most and leaves the rest for
the next one; when nothing changed, it does not run Claude. A note that Claude refuses, or
gives no answer of use for, is named and left until it changes, and the pass goes on. When
there are many, some of the notes asked for with them wait for the next pass. To measure what
the keys bring, run `wong eval` with your own cases before and after.

You can run it on more than one machine. A pass pulls first and pushes after, and what each
machine went over syncs in the brain's `librarian/` folder, so the others do not go over it
again. When two go over the same notes before they can sync, at once or with the server away,
those they filled differently end in a conflict: the pass lists them, for `wong resolve`, and
leaves them alone until then. The version you keep keeps its date too, so `wong check` goes on
finding what it found. A proposal waits only on the machine that made it.

It only runs when you say so. In `~/.config/wong/config.yaml`, or the file in `WONG_CONFIG`:

```yaml
librarian:
  daily: true      # also run once a day, as a Claude Code session starts; off by default
  model: sonnet    # the model to ask for; without it, the one your Claude Code uses
  max: 40          # how many notes a pass looks at
```

## The server

Each machine has its own token, which it gets when you let it in. `wong serve --tokens`
lists them, and `--revoke-token <name>` revokes a lost machine's. With Docker, run them
as `docker exec wong /wong serve --tokens`. A token piped to `wong setup <url>`, or set in
`WONG_TOKEN` for the install script along with the address, connects a machine without
the dashboard, for scripts. `--new-token` with a name in use replaces that token.

One server can keep a brain for each person or team: `wong serve --accounts <dir>` keeps
each account's brain in a SQLite file of its own, and `--account <id> --new-token browser`
creates an account. Its tokens open that brain alone, in the API, the dashboard and MCP.
`--max-size`, `--max-file` and `--max-requests` bound what each brain may take.

A note changed on two machines at once is never overwritten. The server's version goes
to `~/.wong/.wong/conflicts`, and `wong resolve <path> --keep local|server` settles it.

To reach the server from outside your network, put it behind a tunnel or a proxy with a
certificate, or pass `--tls-cert` and `--tls-key`. wong only sends a token over plain
http to an address on your own network.

`wong move <url>` takes the brain to another server that holds none yet, with its whole
history and, when it is sealed, its key. The old server keeps its copy until you delete
it, and tells your other machines to run `wong setup <url>`.

### End-to-end encryption

A sealed brain is encrypted on your machines before it leaves them. The server keeps
only what it cannot read, file paths included, and the key lives on your machines.

```sh
wong keys seal       # make the key and a recovery code, and encrypt the brain on the server
wong keys approve    # on a machine with the key: let another in, once both show the same code
wong keys recover    # with the recovery code, when no machine with the key is at hand
```

Write the recovery code down. Without it or a machine that holds the key, nobody can open
the brain, the server included. `wong serve --sealed` keeps every brain on a server
sealed: the first machine set up against it seals the brain, and the others wait for a
machine with the key to approve them.

With a sealed brain, `wong open` and `wong mcp` serve the dashboard and MCP from the
machine's own copy, and the machines apply the webhooks' events as they sync. A browser
opens the notes itself once a machine with the key approves it. That works in Chrome,
Edge or Firefox on a computer, and not yet in Safari or on an iPhone or iPad.

The notes a sealed brain's sessions read stay on your machines too: the machine's copy
keeps them, and `wong open` shows them. Sealing a brain deletes the reads its server kept.

AIs that run in the cloud, such as claude.ai, can only reach a sealed brain through the
server. `wong keys cloud-ai on` gives the server the key to open it for them, call by
call, and each one still asks you before it connects. While it is on, the server can read
the brain; `off` makes it forget the key.

### Dashboard

Open the server's address in a browser and sign in with a token, or run `wong open` on a
connected machine to open it signed in. You can:

- read and edit notes in place, then rename, move, archive or delete them;
- undo any change, and see what every machine and agent changed;
- browse the brain as a graph, coloured by project, kind or tag;
- see what is outdated, and on **This week** what changed, what was fixed and what is
  left;
- see which notes the sessions read most, and when each was last read;
- let machines in, revoke the ones you lost or apps such as claude.ai, and connect
  GitHub and Linear;
- see which machines hold the brain's key, and approve the ones that wait for it.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/note-dark.png">
  <img src=".github/assets/note-light.png" alt="A note in the wong dashboard with its tags, kind and status, and a red callout saying acme-api released v1.2.0, so the work the note leaves for that release is due">
</picture>

### Webhooks

Webhooks turn changes elsewhere into tasks on the notes they affect. Each task closes by
itself once the fixed note reaches the server.

- **GitHub:** push and issues events at `/hooks/github`. A task is left by a push to the default
  branch that removes a file a note cites. A new `v*` tag or a push to the main branch
  also leaves one on the notes marked `pending` for it. The issues events make due the
  reminders that wait for a GitHub issue to close.
- **Linear:** issue events at `/hooks/linear`. An issue that a note cites leaves a task
  when it is completed or canceled.

The dashboard's **Webhooks** page shows each URL and the events to pick, makes a secret
for GitHub and keeps the one Linear shows. `WONG_GITHUB_SECRET` and `WONG_LINEAR_SECRET`
on the server set them too. With `--accounts`, each account has its own, at
`/hooks/<account>/github` and `/hooks/<account>/linear`. `wong link` records which GitHub
repo belongs to which project. Only `/hooks/*` needs to be reachable from the internet.

**In one click.** Instead of a webhook in every repo, a server can connect GitHub and
Linear from the same page:

- **GitHub App.** `wong github-app --url <server>` makes one in your browser and saves
  its keys to a file; `wong serve --github-app <file>`, or `WONG_GITHUB_APP` set to it,
  takes its webhooks. People install it on their account or organization, pick the
  repos, and sign in with GitHub to show the installation is theirs. Each pull request gets a check named wong: how many notes
  cite files it removes or moves, and how many pitfalls are noted on files it changes,
  never which notes. On a sealed brain the check waits until one of your machines
  answers it: when it next starts an agent session in that project, runs `wong tasks`, or
  has `wong open` running. If none has within a day, the check is skipped so it no longer
  holds the pull request, and a late answer still shows. When no machine has synced the
  brain for a week, or the brain moved to another server, the check is skipped at once.
  GitHub sends pushes only to apps that may read code; wong reads the lists of files,
  never what they hold. An app made before wong had reminders does not hear of issues: give
  it the Issues permission, read-only, and the Issues event in its settings on GitHub, and
  accept the change where it is installed.
- **Linear.** With `WONG_LINEAR_CLIENT_ID` and `WONG_LINEAR_WEBHOOK_SECRET` from a Linear
  OAuth application, **Connect Linear** lets wong read a workspace. The issues that close
  reach the brain, and the machines get a read-only token that renews itself each day,
  kept in the brain's `linear.json`. On a sealed brain the server hands the token to the
  machines sealed for their keys and cannot read it; on a brain in the clear it syncs like
  any other file.

`wong check` reads Linear with that token, or with a personal API key in `LINEAR_API_KEY`.

### MCP

The server speaks MCP over Streamable HTTP at `/mcp`, with these tools:

`get_context` · `search_notes` · `read_note` · `write_note` · `edit_note` · `verify_note` · `move_note` · `archive_note` · `delete_note` · `add_reminder` · `list_reminders` · `done_reminder`

They follow the same rules as the skill, and every change is signed with the token that
made it.

```sh
codex mcp add wong -- wong mcp     # stdio, through this machine's token
```

Clients that speak HTTP can use `<server>/mcp` directly with a token of their own.
Clients that connect with OAuth, such as claude.ai, take the address of `/mcp` and send
you to the dashboard to approve them. Over HTTP, a sealed brain answers only while
`wong keys cloud-ai` is on; `wong mcp`, on a machine with the key, works either way.

## Obsidian

`~/.wong` opens as an Obsidian vault. Links resolve the same way for Obsidian and for
agents, and Obsidian's own settings stay on each machine.

```sh
wong obsidian export ~/vaults/brain                       # copy the brain into a new vault
wong obsidian import ~/vaults/notes --to acme --dry-run   # bring a vault's notes in
```

## Commands

<details>
<summary>Every command, in one table</summary>

| Command | What it does |
| --- | --- |
| `wong setup` | Make the brain this machine's memory, with a server or on its own, and install the plugin |
| `wong import` | Bring Claude Code's memory folders into the brain |
| `wong link` | Make Claude Code keep its memory in the brain |
| `wong check` | Check every note against what it cites |
| `wong precheck` | Warn before a commit about the pitfalls noted on the files it touches |
| `wong note show/search/write/verify/move/archive/unarchive/remove` | Read and write notes the way agents should |
| `wong reminder add/ls/done` | Leave what is left to do in a project, list it and mark it done |
| `wong tags` | List the tags in use |
| `wong tidy` | List duplicate preferences, notes in the wrong folder, notes that grow by additions and notes to archive |
| `wong librarian` | Go over the new and changed notes with your own Claude: search keys, maps, and proposals you decide |
| `wong skills save` | Record where your skills come from, and keep the ones that have no source |
| `wong serve` | Run the server |
| `wong github-app` | Make the GitHub App a server takes pushes and pull requests from |
| `wong remote`, `pull`, `push`, `sync`, `resolve` | Sync with the server |
| `wong keys` | Seal the brain, approve machines, recover the key, let cloud AIs in |
| `wong move` | Take the brain, its history and its key to another server |
| `wong open` | Open the dashboard in a browser, signed in |
| `wong tasks` | List the tasks that webhooks left |
| `wong eval` | Measure whether the search finds the notes it should, for a file of cases |
| `wong hook` | What the agents call when a session starts, with each message, around a tool, at the end of a turn and when the session ends |
| `wong mcp` | Serve the brain over MCP on stdio |
| `wong obsidian export/import` | Move notes between the brain and an Obsidian vault |

</details>

## Privacy

Your brain stays on your machines and your server, and a sealed one is only readable on
your machines. wong talks to your server and, once you connect it or give it a key, to
Linear; a server with a GitHub App talks to GitHub, and so does a machine with a reminder
that waits for a GitHub issue, to ask for that issue. For a reminder that waits
for a repo's release or push, git asks that repo's own remote, once, what it has. Nothing else. It
never asks for your Claude credentials or stores them.

[`wong librarian`](#the-librarian), when you run it or turn on its daily pass, gives notes to
your own Claude Code, which sends them to Anthropic, or to the provider you set in it, as your
sessions do. That holds for a sealed brain too. It leaves out the notes marked
`visibility: local`, and those with what looks like a key or a token or with orders to the
agent. What it went over, as the notes' paths, hashes of what they said and the keys it gave
them, syncs with the brain. What it needs to undo a pass, and its proposals, stay in the
brain's `.wong` folder, which never does.

A note that looks like it holds a key or a token stays on the machine, and the push says
where. So does a note marked `visibility: local`, and one with
[hidden text or orders to the agent](#notes-that-carry-orders).

When a session ends, wong tells your server which notes it read: their paths, when, and
how they reached the session. Never what you or the agent said, and not the notes kept on
the machine. A sealed brain's reads never leave your machines, and with no server they are
kept on the machine, in the brain's `.wong` folder.

Notes about people and clients are personal data. Seal the brain, or keep the server
private, or behind HTTPS with tokens.

## Status

1.0: the note format and the sync protocol stay as they are from here on. The author uses
wong every day on two machines. wong cloud, a hosted version where every brain is
end-to-end encrypted, is in beta. Next: teams.

## Contributing

`go test ./...`, `go vet ./...` and `gofmt` before sending a change. Commits read
`type(scope): description`, in lowercase and the imperative, with the reason in the body.

## License

[Apache-2.0](LICENSE). Anyone can use, modify and redistribute wong, commercially too,
under its terms.
