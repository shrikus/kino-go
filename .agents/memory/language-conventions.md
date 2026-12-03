---
name: language-conventions
description: Language — talk to the user in Russian; what viewers and admins read (UI, user docs, release notes) in Russian; code, commits, developer docs and agent memory in English
metadata:
  type: feedback
---

- Conversation with the user — **Russian** (mixed-in Ukrainian words or swearing are not a cue to switch).
- What viewers and admins read — **Russian**: the client's UI, README, release notes, the user docs (`docs/install.md`,
  `config.md`, `users.md`, `concepts.md`, `android.md`, `tizen/README.md`).
- What developers read — **English**: code comments, git commit messages, CONTRIBUTING, `docs/modules.md`,
  `CLAUDE.md`, `AGENTS.md`, agent memory (`.agents/memory/*.md`).

**Why:** the maintainers' convention (CLAUDE.md «Working rules»): the people who run KinoGo read Russian, contributors
read English. (An older version of this note said all docs were English — it was wrong, fixed 2026-12-02.)

**How to apply:** reply in Russian; user-facing text and user docs in Russian; code, comments, commits, developer docs
and memory in English.
Related: [[commit-no-coauthor]].
