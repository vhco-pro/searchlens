# Repository instructions

Read the personal conventions at
https://github.com/vhco-pro/docs/blob/c895119527832e4f9df65068a05535ead82690b0/AGENTS.md
and follow the task routes there before implementation.

For all code, read conventions/coding.md at that revision.
To specify, plan or implement a feature, read conventions/feature-documents.md.
For Go, also read conventions/go.md; for CI and releases, conventions/delivery.md
and knowledge/shared-delivery.md. Edit prose with guides/humanize-prose.md.
When onboarding or bootstrapping, read the matching guides/ page.

Load only the relevant documents. If they are inaccessible, report it and stop.
Preserve this repository's local instructions; report a conflict instead of
silently overriding either source.

## Product profile

searchlens is a single-user command-line tool. It saves read-only Google Search
Console, Bing Webmaster Tools and Chrome UX Report data for sites the user owns,
as dated JSON files that SEO assessments and change measurements can cite. It is
new and has one user, the owner. What is at stake: the user's Google sign-in
token and API keys, which must never leak into exports or logs, and the
correctness of the numbers, since later decisions compare them.

## Local commands and constraints

Run these before committing Go changes; CI runs the same set:

```bash
go vet ./...
go test -count=1 ./...
golangci-lint run
govulncheck ./...
```

- Tests never call Google or Bing. Use `httptest` fakes.
- Never commit OAuth client files, tokens or API keys.
