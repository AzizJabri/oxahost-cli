# oxahost-cli

Unofficial command line for [Oxahost](https://www.oxahost.tn): manage your
domains and DNS records from your terminal, without the web panel.

> Not affiliated with or endorsed by Oxahost. It uses your own client-area
> account and does exactly what you could do by hand in the web panel.

## Install

`oxahost` is a single file with nothing else to install. Only `oxahost login`
needs a browser: Chrome, Edge, Brave or Chromium.

**Windows** (PowerShell):

```powershell
$dir = "$env:LOCALAPPDATA\Programs\oxahost"
$arch = if ($env:PROCESSOR_ARCHITECTURE -eq "ARM64") { "arm64" } else { "amd64" }
Invoke-WebRequest -UseBasicParsing "https://github.com/AzizJabri/oxahost-cli/releases/latest/download/oxahost_windows_$arch.zip" -OutFile "$env:TEMP\oxahost.zip"
Expand-Archive "$env:TEMP\oxahost.zip" $dir -Force
[Environment]::SetEnvironmentVariable("Path", [Environment]::GetEnvironmentVariable("Path", "User") + ";$dir", "User")
```

Then open a new terminal. To update, run the first four lines again.

**Linux and macOS**:

```bash
os=$(uname -s | tr '[:upper:]' '[:lower:]')
arch=$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')
mkdir -p ~/.local/bin
curl -fsSL "https://github.com/AzizJabri/oxahost-cli/releases/latest/download/oxahost_${os}_${arch}.tar.gz" | tar -xz -C ~/.local/bin oxahost
```

`~/.local/bin` must be on your `PATH`. Run it again to update.

**With [Go](https://go.dev/dl/)**, on any system:

```bash
go install github.com/AzizJabri/oxahost-cli/cmd/oxahost@latest
```

Or download a file yourself from the
[releases page](https://github.com/AzizJabri/oxahost-cli/releases), which also has
`checksums.txt`. The files are not signed, so Windows or macOS may warn about one
downloaded with a browser.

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
It is used directly and nothing is written to disk:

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

oxahost logout
oxahost completion --help                # shell completion
```

Record names are relative to the zone (`www`, `_dmarc`, `@` for the apex);
full names like `www.example.tn.` are accepted too.

### Scripts and AI agents

* `--json` prints JSON on stdout; messages and questions go to stderr.
* Prefer `dns set`: it finds the record by name and type, does nothing when the
  record is already right, and is safe to repeat.
* `dns update` and `dns delete` ask first. Without a terminal to answer, they
  change nothing; pass `--yes` to skip the question.
* Exit codes: `0` done, `1` error, `2` not logged in or session expired (a person
  must run `oxahost login`), `130` interrupted.

Something like this in an agent's instructions is enough:

```text
Manage DNS with the `oxahost` command. Read with `oxahost --json dns list DOMAIN`.
Create or change a record with `oxahost dns set DOMAIN -t TYPE -n NAME -c VALUE`.
Never pass --yes to `dns delete` or `dns update` without asking me first.
If a command exits with code 2, stop and ask me to run `oxahost login`.
```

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
| `internal/portal` | client area: page parsers, sessions, verified DNS writes |
| `internal/portal/portaltest` | in-memory copy of the panel with made-up data, for tests |
| `internal/browser` | browser login over the DevTools protocol |
| `internal/hostbill` | HostBill User API |
| `internal/session`, `internal/model` | session file, shared types |

See [CONTRIBUTING.md](CONTRIBUTING.md) and [SECURITY.md](SECURITY.md).

## License

MIT
