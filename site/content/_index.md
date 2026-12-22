---
title: jackstay
description: "For parallel coding agents: jst counts each test pass at a commit, records every command in a queryable journal, ties changes to task cards, reviews them with Claude Code or Codex, and lands them once required checks pass. With the test cache on, proven passes are reused, not rerun; sessions work in separate worktrees, which jst can make; commands that destroy work are refused."
layout: hextra-home
jackstay_source: site/content/_index.md
---

{{< jackstay-home >}}
script=$(curl -q --proto '=https' --tlsv1.2 -fsSL https://raw.githubusercontent.com/zima-oss/jackstay/main/install.sh) && sh -c "$script"
{{< /jackstay-home >}}
