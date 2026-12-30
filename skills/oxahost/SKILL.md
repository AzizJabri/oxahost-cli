---
name: oxahost
description: Reads and changes DNS records of domains hosted at Oxahost (oxahost.tn) with the `oxahost` command line. Use it when the user wants to list, add, change or delete a DNS record (A, AAAA, CNAME, MX, TXT, SRV, NS), point a domain or subdomain at a server, add a verification, SPF, DKIM or DMARC record, or look up a domain's expiry or nameservers, and the domain is at Oxahost.
---

# Oxahost DNS

These are live DNS records: a wrong change can take a website or email offline.

## Rules

1. **Read before you write.** List the records with that name first.
2. **Ask before you replace or delete.** Show the user the exact record (type,
   name, value) and what will change, and wait for a yes. Only then use `--yes`.
   Adding a record the user asked for needs no extra question.
3. **Exit code 2 means not logged in.** Stop and ask the user to run
   `oxahost login`; they must solve a captcha in a browser. Do not retry. Never
   ask for their password or cookie, and never read files in `~/.config/oxahost`.
4. **Change only what was asked.** Do not tidy up other records.

## Read

```bash
oxahost --json dns zones                             # zones you can edit
oxahost --json dns list example.com                  # every record
oxahost --json dns list example.com -n www           # one name, all types
oxahost --json dns list example.com -t TXT -n '@'    # one name and type
oxahost --json domains info example.com              # expiry, status, nameservers
```

`dns list` prints a JSON list, `[]` if nothing matches:

```json
[{"id": "12", "name": "www", "type": "A", "content": "203.0.113.10", "ttl": 3600, "priority": null, "comment": null}]
```

DOMAIN is always the zone (`example.com`), never a subdomain. NAME is relative to
it: `www`, `_dmarc`, `api.staging`, or `'@'` for the domain itself. Always quote
`'@'`; PowerShell fails without the quotes.

## Create or change: `set` or `add`?

**`set` replaces.** If exactly one record has that name and type, `set` overwrites
its value. If there is none, it creates one. If there are several, it fails.

* **One value per name** (CNAME, or an A record for a single server): use `set`.
  It is safe to repeat.

  ```bash
  oxahost --json dns set example.com -t A -n www -c 203.0.113.10
  ```

* **Several values can share a name** (TXT, MX, NS, or A records for several
  servers): use `add` for an additional value, after checking that it is not
  there yet.

  ```bash
  oxahost --json dns add example.com -t TXT -n '@' -c 'google-site-verification=abc'
  oxahost --json dns add example.com -t MX -n '@' -c mail.example.com -p 10
  ```

  Using `set` here can destroy a record: a verification TXT on `'@'` would replace
  the SPF record if that is the only TXT there.

* **SPF:** a name may have only one TXT starting with `v=spf1`. To allow another
  sender, change that record, keeping its other parts.
* **CNAME:** a name with a CNAME cannot have other records, and `'@'` cannot be a
  CNAME. Remove what is in the way only after the user agrees.

`--ttl` accepts only 600, 3600, 43200, 86400 or 172800. Leave it out unless the
user asks or the command says it is needed. TXT values must not contain double
quotes (`"`): the panel damages them. SRV: `-p` is the priority and `-c` is
`"WEIGHT PORT TARGET"`.

## Change one of several, or delete

These need a record id. **Ids are positions: any change can renumber them.**

1. List the name and type with `--json` and find the record by its value.
2. Show it to the user and get a yes.
3. List again, take the id from that list and run one command at once:

   ```bash
   oxahost --json dns update example.com 12 -c 203.0.113.20 --yes
   oxahost --json dns delete example.com 12 --yes
   ```

4. Check that the printed record is the one you meant. If it is not, tell the user
   immediately, and offer to undo it (see below).

For several records, repeat all of step 3 for each one. Never reuse an old id. A
record's type cannot be changed: delete it and add a new one.

## Undo

Every command that changes a zone first saves all its records and prints the name
of that backup on stderr. If a change was wrong:

```bash
oxahost --json dns restore example.com                    # automatic backups, newest first
oxahost --json dns restore example.com BACKUP --dry-run   # what restoring one would do
oxahost --json dns restore example.com BACKUP --yes       # do it
```

Show the user the `changes` of the dry run and get a yes before using `--yes`: a
restore also reverts anything else that changed since that backup. It keeps records
that are not in the backup; `--exact` deletes them, so use it only if the user asks
for exactly that. BACKUP may also be a file from `oxahost dns backup example.com`.

## Afterwards

* Exit code 0 means the change was saved: the command re-reads the zone to check.
  Exit code 1 is an error, explained on stderr. If it says that a change could not
  be confirmed, list the records before trying again.
* Tell the user what changed, including the old value if there was one.
* Resolvers may return the old value until its old TTL has passed. That is not a
  reason to change the record again.
* If a saved change never shows up, compare `oxahost --json domains ns example.com`
  with the zone's NS records. If they differ, DNS is managed elsewhere.

## Not possible

CAA records, editing SOA records, and changing nameservers with a normal browser
login. For anything else, see `oxahost COMMAND --help`. If the command is missing,
send the user to https://github.com/AzizJabri/oxahost-cli#install.
