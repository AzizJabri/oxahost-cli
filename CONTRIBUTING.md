# Contributing

```bash
gofmt -l .        # must print nothing
go vet ./...
go test ./...
```

- Tests must not touch the network or open a browser. Client-area tests use
  `internal/portal/portaltest`; when the real panel behaves differently, teach
  the fake portal first, then fix the code.
- Never put real data in the repository: no real domains, IPs, account ids,
  cookies or saved panel pages. Use `example.tn` and `192.0.2.x`.
- When trying changes against a real account, only write to throwaway records
  (e.g. a TXT record named `_oxahost-cli-test`).
- Captcha solving and firewall evasion are out of scope and will not be merged.
