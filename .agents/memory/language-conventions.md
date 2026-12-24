---
name: language-conventions
description: Language — talk to the user in Russian; what viewers and admins read (UI, user docs, release notes) in Russian; code, commits and agent memory in English; all docs in Russian
metadata:
  type: feedback
---

- Conversation with the user — **Russian** (mixed-in Ukrainian words or swearing are not a cue to switch).
- What viewers and admins read — **Russian**: the client's UI, README, release notes, all of `docs/`,
  `tizen/README.md`, CONTRIBUTING.
- **English**: code comments, git commit messages,
  `CLAUDE.md`, `AGENTS.md`, agent memory (`.agents/memory/*.md`).

**Why:** the maintainers' convention (CLAUDE.md «Working rules»): the people who run KinoGo read Russian. `docs/modules.md`
and CONTRIBUTING were English till 2026-12-24: the maintainer reads no English and asked for them in Russian.

**How to apply:** reply in Russian; user-facing text and all docs in Russian; code, comments, commits and memory in English.
Related: [[commit-no-coauthor]].
