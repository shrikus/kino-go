---
name: commit-no-coauthor
description: NEVER add a Co-Authored-By / AI trailer or any mention of AI to git commits
metadata:
  type: feedback
---

Commit messages end with meaningful text — no `Co-Authored-By` trailer for an AI, no "generated with" lines. The repo's
`.githooks/commit-msg` cuts such lines anyway (enable with `git config core.hooksPath .githooks`).

**Why:** the maintainers are strongly against it.

**How to apply:** write commit messages without a co-authorship tail, even when a tool's default adds one.
Related: [[language-conventions]].
