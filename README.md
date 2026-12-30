# oxahost-cli

Unofficial command line for [Oxahost](https://www.oxahost.tn): manage your
domains and DNS records from your terminal, without the web panel.

> Not affiliated with or endorsed by Oxahost. It uses your own client-area
> account and does exactly what you could do by hand in the web panel.

## Install

**Linux and macOS**

```bash
curl -fsSL https://raw.githubusercontent.com/AzizJabri/oxahost-cli/main/install.sh | sh
```

**Windows** (PowerShell)

```powershell
irm https://raw.githubusercontent.com/AzizJabri/oxahost-cli/main/install.ps1 | iex
```

Run the same line again to update. You can read the scripts first:
[install.sh](install.sh), [install.ps1](install.ps1). They download the latest
[release](https://github.com/AzizJabri/oxahost-cli/releases) from GitHub, verify
its checksum and install a single file for your user only, without admin rights.

**With [Go](https://go.dev/dl/)**: `go install github.com/AzizJabri/oxahost-cli/cmd/oxahost@latest`

`oxahost login` also needs Chrome, Edge, Brave or Chromium.

<details>
<summary>Options and uninstalling</summary>

Set `OXAHOST_VERSION` (e.g. `0.1.0`) or `OXAHOST_INSTALL_DIR` before running the
script to choose a version or a folder:

```bash
curl -fsSL https://raw.githubusercontent.com/AzizJabri/oxahost-cli/main/install.sh | OXAHOST_VERSION=0.1.0 sh
```

To uninstall, run `oxahost logout`, then delete the program
(`~/.local/bin/oxahost`, or the folder `%LOCALAPPDATA%\Programs\oxahost` on
Windows) and `~/.config/oxahost`, which also holds the automatic backups. On Windows, also remove the folder from your
user PATH.

</details>

## Logging in

```bash
oxahost login
```

A browser window opens on the Oxahost login page. Sign in as usual (password,
captcha, 2FA code). If you are still logged in there, you don't have to do
anything. The CLI then opens the client area in that window, picks up the
session, closes the window and prints `Logged in as ...`.

How it works, and why:

* Oxahost blocks the HostBill User API (`https://my.oxahost.tn/api` answers
  `403`) and protects its login form with reCAPTCHA, so a CLI cannot log in on
  its own. Instead the CLI starts your browser with a **dedicated profile**
  (`~/.config/oxahost/browser-profile`, never your everyday profile), lets you
  log in, and reads that window's session cookie over the Chrome DevTools
  protocol. Your password never passes through the CLI.
* Oxahost ties a session to the browser's exact User-Agent **and to your public
  IP address**. The CLI stores the cookie with that User-Agent in
  `~/.config/oxahost/session.json` (mode `0600`). On another network (mobile
  data, a VPN, a router that got a new address) you are logged out; the same
  session works again once you are back on the first one.
* Sessions expire after a while and cannot be refreshed. Commands then exit with
  code `2` and ask you to run `oxahost login` again.

### Not suitable for CI

A person has to solve the captcha, and the session only works from the IP
address of that login, so it is of no use on hosted CI runners. If you need
unattended DNS changes, host the DNS zone at a provider with an API.

On a machine without a browser **behind the same public IP address** (a
container, a VM, a server at home) you can pass a session in the environment.
It is used directly and never written to disk (backups of a zone you change are):

```bash
export OXAHOST_COOKIE="<SESSIDc499 value>"
export OXAHOST_USER_AGENT="<navigator.userAgent of that browser>"
oxahost dns list example.tn
```

## Commands

```bash
oxahost whoami

oxahost domains list
oxahost domains info example.tn          # dates, auto-renew, nameservers
oxahost domains ns example.tn

oxahost dns zones
oxahost dns list example.tn              # grouped by type, fits your terminal
oxahost dns list example.tn --type MX --name @
oxahost dns list example.tn --wide --all # full values, include the SOA record
oxahost dns set example.tn -t A -n www -c 203.0.113.10    # create or update
oxahost dns add example.tn -t A -n www -c 203.0.113.10 --ttl 3600
oxahost dns add example.tn -t MX -n @ -c mail.example.tn -p 10
oxahost dns add example.tn -t SRV -n _sip._tcp -c "5 5060 sip.example.tn" -p 10
oxahost dns update example.tn 42 -c 203.0.113.20   # shows the record, asks, keeps other fields
oxahost dns delete example.tn 42                   # asks first; -y to skip

oxahost dns backup example.tn                      # all records, to a file
oxahost dns restore example.tn                     # list the automatic backups
oxahost dns restore example.tn FILE --dry-run      # what would change
oxahost dns restore example.tn FILE                # shows the changes, asks

oxahost logout
oxahost completion --help                # shell completion
```

Record names are relative to the zone (`www`, `_dmarc`, `@` for the apex);
full names like `www.example.tn.` are accepted too.

### Backup and restore

**Before the first change a command makes, the whole zone is saved** in
`~/.config/oxahost/backups`; the last 50 copies per domain are kept. This costs no
extra requests. To undo something, restore the copy that the command named:

```bash
oxahost dns restore example.tn                                  # find it
oxahost dns restore example.tn 20270105T101500.000Z --dry-run   # check
oxahost dns restore example.tn 20270105T101500.000Z             # do it
```

`dns restore` adds missing records and gives changed ones their old value back.
Records that are not in the backup are kept, unless you pass `--exact`, which
deletes them. The SOA record and the domain's own NS records are never changed.
If it stops halfway, run it again to do the rest.

The panel only stores certain [TTLs](#dns-notes): an older record with, say, 14400
comes back with the next lower one, 3600. Backups need a browser login, not `--api`.

### Scripts

* `--json` prints JSON on stdout; messages and questions go to stderr.
* `dns set` finds the record by name and type, does nothing when it is already
  right, and is safe to repeat. It **replaces** the value of a single match, so
  use `dns add` for another TXT, MX or NS record with the same name.
* `dns update` and `dns delete` ask first. Without a terminal to answer, they
  change nothing; pass `--yes` to skip the question.
* Exit codes: `0` done, `1` error, `2` not logged in or session expired (a person
  must run `oxahost login`), `130` interrupted.
* Help and results are in colour on a terminal and plain text when piped. Set
  `NO_COLOR=1` to turn colours off.

### AI agents

[`skills/oxahost/SKILL.md`](skills/oxahost/SKILL.md) teaches an AI agent to use
`oxahost` safely: read first, ask before replacing or deleting, and stop when you
need to log in.

* **Agents that support skills:** copy the `skills/oxahost` folder into the
  agent's skills folder, e.g. `~/.claude/skills/` for Claude Code or
  `~/.codex/skills/` for Codex.
* **Anything else, including local models:** add the text of `SKILL.md` to the
  system prompt or to your project's `AGENTS.md`. The model needs a tool that runs
  shell commands.

The rules are instructions, not a lock: keep your agent's own approval prompt on
for `oxahost` commands that change something.

### DNS notes

* **Record ids are positions in the zone**, not permanent ids: deleting a record
  renumbers the ones after it. Use an id straight after `dns list`.
* **TTL** must be one of `600, 3600, 43200, 86400, 172800`; the panel stores
  anything else as 600. New records default to 600. Records created elsewhere may
  carry other TTLs (e.g. 14400); changing one of those needs an explicit `--ttl`,
  instead of silently resetting it to 600.
* **Every change is confirmed** by re-reading the zone, and only reported as done
  when the panel really stored what was sent. Panel errors (e.g. an invalid IP)
  are shown as they are.
* The panel damages TXT values that contain double quotes (`"`). Such a write is
  reported as failed, but leaves a wrong record behind to correct or delete.
* The panel has no CAA records. SOA records can only be viewed. A record's type
  cannot be changed; delete it and add a new one.
* Panels that split domains or zones over several pages are not handled: only the
  first page is read.
* Where your zones live is remembered in `~/.config/oxahost/zones.json` to save
  requests. It is checked on every use and removed by `oxahost logout`.

## The HostBill User API (`--api`)

There is also a client for the HostBill User API (email/password login with MFA,
token refresh, nameserver changes, both DNS back ends). Oxahost currently blocks
that API; it is kept for the day they enable it, and for other HostBill-based
providers:

```bash
oxahost --base-url https://billing.example.com/api login --api
```

Ordering, renewing and transferring domains, and anything else that creates
invoices, is left out on purpose.

## Development

```bash
go vet ./... && go test ./...
```

Pushing a tag like `v0.2.0` runs the tests and publishes a release with binaries
for Windows, Linux and macOS.

| Package | |
|---|---|
| `internal/cli` | commands and output |
| `internal/backup` | zone backup files |
| `internal/portal` | client area: page parsers, sessions, verified DNS writes |
| `internal/portal/portaltest` | in-memory copy of the panel with made-up data, for tests |
| `internal/browser` | browser login over the DevTools protocol |
| `internal/hostbill` | HostBill User API |
| `internal/session`, `internal/model` | session file, shared types |

See [CONTRIBUTING.md](CONTRIBUTING.md) and [SECURITY.md](SECURITY.md).

## License

MIT
