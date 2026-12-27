# Contributing to FinDiff

Thank you for helping. Bug reports, ideas and translations are as welcome as code.

## Bugs, ideas and questions

- Bugs, ideas and questions: [Discussions](https://github.com/NETWORKINI/FinDiff/discussions).
- Security holes: please **not** in public. See [SECURITY.md](SECURITY.md).
- Do not post real data, passwords or connection addresses. Invent an example.

## Sending a change

1. For anything bigger than a small fix, open a discussion first, so that no work is lost.
2. Make the change on a branch of your fork. [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md) explains how to run FinDiff and its tests.
3. Add a test that fails without your change.
4. Check it:
   ```bash
   cd backend && gofmt -l . && go vet ./... && go test ./...
   cd ../frontend && npm ci && npm run lint && npm test && npm run build
   cd ../e2e && npm ci && npm test
   ```
5. Texts in the interface go into both `en.json` and `fr.json`.
6. Open the pull request and tick the box for the contributor agreement.

Two rules of the project:

- **Monitoring never writes to a monitored database.** Every query goes through the read-only guard ([docs/READONLY.md](docs/READONLY.md)).
- New source files start with `SPDX-License-Identifier: AGPL-3.0-only`. New dependencies need a compatible licence; run `make licenses` after adding one.

## The contributor agreement (CLA)

FinDiff is free software under the AGPL-3.0-only, and stays available under it. The owner also wants to be
able to sell a commercial licence to companies that cannot use the AGPL, which helps to pay for the work on
FinDiff. That is only possible when the owner has permission for every line.

So each pull request needs your agreement to [CLA.md](CLA.md). In short:

- **You keep the copyright** in your work, and may use it anywhere else.
- **You allow the owner to license your contribution to others, including under a commercial licence.** You are not paid for that.
- **Your contribution stays public** under the AGPL-3.0-only in this repository.
- You confirm that you have the right to give it. If you write code for an employer, ask there first.

Only the text in `CLA.md` counts, not this summary. You agree by ticking the box in the pull request; a check
stays red until you do. If you do not want to agree, a bug report or an idea still helps a lot.
