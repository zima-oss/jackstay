# W-151 — Cards are the foundation of stage work; a factory may come later as an add-on

Date: 2026-12-17.

Superseded in part by [W-157](W-157-jackstay-helps-the-harness-decides.md): jackstay writes no card
briefs, takes no subagent reports, carries no questions to the owner, acceptance evidence or cost per
card, and refuses no held card by default. The clone tier holds no briefs or subagent reports. Cards
as the foundation, the stage board, `jst cards next`, batch blame and the three tiers stand.

## Context

The plan for cards in multi-slice stages left views, scheduling, leases, questions and cost per
card to a later "factory" with its own goal store. Waiting for it would hold back what an adopter
running multi-slice stages needs now, and build twice what the factory would replace.

## Decision

- **Cards are the foundation.** A card is a goal and a stage is a graph of cards. What stage work
  needs (a card brief with the test scopes its paths reach, subagent reports, a stage board,
  `jst cards next` and waves, a lease per card, questions to the owner, acceptance evidence, cost
  per card, batch blame) is built on cards. A factory or autopilot may come later as an add-on over
  cards, when it is needed; there is no separate goal store.
- **Storage in three tiers**:
  - tracked in the repository: what travels with the project (questions inside cards, card states;
    answers name the project's decision records);
  - per clone, under the git common directory (`.git/jackstay/`): coordination shared by every
    worktree of the clone and gone with it (briefs, subagent reports);
  - per machine, in the jackstay home (`~/.jackstay`): the existing per-machine stores.

## Consequences

- No database is added for stage work.
- Every new command and key follows W-150.
- W-152 refines this record: the card lease is derived rather than stored, and answers are kept in
  the card.
