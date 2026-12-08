# OllinOne

OllinOne is a self-hosted hub for an all-in-one app suite. This repo holds only the Core (the OllinOne operating system) and the Hub (its web app), with no apps. The hub provides an app shop, both OllinOne-approved and public, and handles security and every app's database. Removing an app keeps its data so the user can reinstall it later.

## Agent skills

### Issue tracker

Issues live in GitHub Issues for arthursyberg/OllinOne, managed with the `gh` CLI. See `docs/agents/issue-tracker.md`.

### Triage labels

Uses the five default labels: `needs-triage`, `needs-info`, `ready-for-agent`, `ready-for-human` and `wontfix`. See `docs/agents/triage-labels.md`.

### Domain docs

Single-context: one `GLOSSARY.md` and `docs/adr/` at the repo root. See `docs/agents/domain.md`.
