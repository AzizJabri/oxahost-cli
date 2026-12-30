# Security

Please report vulnerabilities privately through GitHub (**Security > Report a
vulnerability**), not in a public issue.

What to know when using this tool:

- `~/.config/oxahost/session.json` holds a live session: someone who has it and
  shares your public IP address can act as you in the client area until it
  expires. It is created with mode `0600` (Windows relies on your user profile's
  permissions instead). `oxahost logout` ends the session on the server and
  deletes it.
- Prefer `OXAHOST_COOKIE` to `--cookie`, which ends up in shell history.
- During `oxahost login` the browser window listens for DevTools connections
  on a random local port. Other programs on the same computer could connect to
  it until the window closes, so do not log in on a machine you do not trust.
- Your password is typed in the browser only. The CLI never sees it, except
  with `login --api`, which sends it to the API and does not store it.
- A session gives access to the whole account. A script or AI agent that can run
  `oxahost` can change your DNS records.
