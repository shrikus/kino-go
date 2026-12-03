---
name: node-via-nvm
description: Node.js only through nvm (versions switchable, nothing system-wide) — never tarballs, apt or NodeSource
metadata:
  type: feedback
---

Node.js is installed only through nvm. Scripts load it with `export NVM_DIR="$HOME/.nvm"; . "$NVM_DIR/nvm.sh"`
(non-login shells don't read .bashrc).

**Why:** the maintainers' convention for Node toolchains (switchable versions, nothing system-wide).

**How to apply:** client builds (`client/`, Vite) run through nvm's node; never install Node system-wide.
