## What this changes

<!-- What and why, in a few sentences. Link the issue: "Closes #123". -->

## How it was tested

<!-- The commands you ran and what they showed. -->

## Checklist

- [ ] The change is a whole slice: migration, query, service, API, interface, authorization and tests, as it needs.
- [ ] Every new or changed endpoint checks permissions on the server, and administrative changes are audited.
- [ ] English and Arabic both work (logical CSS properties, `<bdi>` around mixed text), at phone width too.
- [ ] No passwords, tokens, keys or file contents reach a log, a test fixture or this pull request.
- [ ] `make lint`, `make typecheck`, `make test-web` and the affected Go tests pass.
- [ ] The OpenAPI file in `api/` matches any API change.
