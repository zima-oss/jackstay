---
title: jackstay
description: "For parallel coding agents: jst runs your tests and counts each pass at a commit, reviews changes with Claude Code or Codex, and lands them only on that evidence. With the test cache on, proven passes are reused instead of rerun, each session works in its own worktree, and commands that destroy work are refused."
layout: hextra-home
jackstay_source: site/content/_index.md
---

{{< jackstay-home >}}
script=$(curl -q --proto '=https' --tlsv1.2 -fsSL https://raw.githubusercontent.com/zima-oss/jackstay/main/install.sh) && sh -c "$script"
{{< /jackstay-home >}}
