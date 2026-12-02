# Contributing to thin-HA

thin-HA is built by one developer for now. These are the rules every change follows, also for that one developer.

## Before you start
- Read [docs/dev-guidelines.md](docs/dev-guidelines.md): how code is written, reviewed and merged. Each rule says how it is enforced.
- The order of work is in [docs/roadmap.md](docs/roadmap.md). New ideas go through the feature admission rule ([requirements §2.3](docs/requirements.md)), not into the current milestone.
- The public contracts (API, WebSocket, rule formats) are in [docs/contracts.md](docs/contracts.md). Changing one follows [contracts.md §8](docs/contracts.md#8-changing-a-contract).

## Making a change
1. Branch from `main` with a short name (`feat/automation-wait`, `fix/dst-skip`). Keep branches under a week.
2. Keep PRs small (about 400 changed lines of non-generated code).
3. Title the PR with [Conventional Commits](https://www.conventionalcommits.org/) (`feat:`, `fix:`, `docs:`, …). The title becomes the squash commit message.
4. Fill in the PR template. Unticked boxes need a written reason.
5. Update the docs and `CHANGELOG.md` in the same PR as the behaviour change.

## Checks
All merge gates are listed in [docs/cicd.md §3](docs/cicd.md#3-quality-gates). They run on every PR. A PR merges only when all of them are green.

## Licence
thin-HA is licensed under the [Apache License 2.0](LICENSE). By contributing, you agree that your contribution is licensed under it too. Zigbee2MQTT (GPL-3.0) is bundled unmodified as a separate program ([stack.md §6](docs/stack.md#6-licensing)).
