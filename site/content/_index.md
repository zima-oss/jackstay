---
title: jackstay
description: Work that is proven is not done twice and is not lost. jackstay counts the tests a change passed and, with its cache on, can reuse a pass on the same inputs, lands a change once its checks are confirmed, and refuses commands that destroy uncommitted work.
layout: hextra-home
jackstay_source: site/content/_index.md
---

{{< jackstay-home >}}
script=$(curl -q --proto '=https' --tlsv1.2 -fsSL https://raw.githubusercontent.com/zima-oss/jackstay/main/install.sh) && sh -c "$script"
{{< /jackstay-home >}}
