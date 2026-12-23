package land

// help is `jst land --help`.
const help = `usage:
  jst land [--change N|URL] [--title T] [--body-file F] [--card ID]... [--closes [ID]]... [--reason TEXT]
           [--binding-defaults | --no-binding-defaults] [--prepare | --confirm] [--plan]
           [--timeout S] [--interval S] [--lines N]
  jst land status [--change N|URL]
  jst land find (--head BRANCH | --search TEXT) [--repo URL] [--state STATE] [--wait S]

Push the branch, open the change request, wait for the checks the base's rules require (and those
land.checks lists), and merge at the head that was checked. The plan is printed first. The agent
merges only when land.autonomy is merge-when-green and the change touches no path
land.human_paths lists; any other change stops ready for a person, who merges it on the host's page or with --confirm. Checks that
are not required are reported, never waited for and never blocking. Autonomy and checks are read
from the base's jackstay.json; human paths from the base's and the change's. This checkout is
never switched, pulled or rebased.

Where land.changed_pass is on (unset: when the base's test section has selection or a changed
scope), a merge needs a passing ` + "`jst test changed`" + ` (or the base's top scope: the last of test.selection.order, else gate) on a tree clean at its start
and its end, for exactly the change's head and its merge base with the base, read from the run log:
the selection runs from the merge base, so the base's tip moving on needs no rerun. Where a step
or scope of the head's test section holds {base}, which may read the tip, the pass must also have
run on the base commit it merges onto. A step that reads the default branch without the {base} word (a hard-coded
origin/main) is not seen: write {base} there, or set land.changed_pass accordingly. It is looked
for before the push and again before the merge; any other pass at the head is refused as "base
moved", never re-checked, and the refusal names what it looked for.

  --change N|URL   an existing open change request from this branch
  --title T        the new change request's title
  --body-file F    its description, from a file (without it, one from the branch's commits: one
                   commit's body or the list of their subjects, without its metadata lines, then
                   one block read from their whole messages: every line that says what a commit
                   reverts, the newest Changes: line, one Card line naming every card their Card
                   lines name, ID (closes) where any closes it, and every Batch-member: line)
  --card ID        the card the change is for (repeatable), or none with --reason; needed only
                   where neither the commits nor --body-file give a Card line (without
                   --body-file, the commits' revert and Batch-member: lines are kept beside
                   it); on an open change request it replaces the Card line of the description
                   Where the base's cards.unit is pr, a description that lacks a card, an ID
                   (closes) or a Batch-member: line one of the branch's commits gives is refused,
                   with the lines to paste (card-line-incomplete), unless the base has landed it
                   since that commit left it (a lower stacked branch, squash-merged)
                   Without --card, the cards the branch is bound to (jst start --card, jst cards
                   assign) stand in for it, unless cards.binding_defaults is false: they join the
                   commits' lines in a new change request's description; an open one, or a
                   --body-file, is left as it is unless --closes is given. The base must have a
                   cards section; where its cards.unit is commit, none is taken
  --closes [ID]    the change finishes the cards (--card's, else the bound ones): all of them,
                   or the one named (repeatable); they are written ID (closes), and each card's
                   file in the merge must say state done or verified (card-closes-open)
  --binding-defaults, --no-binding-defaults
                   take the cards the branch is bound to, or leave them, whatever
                   cards.binding_defaults says (default true; read from the committed jackstay.json
                   on cards.branch, after the base is fetched; another cards.branch is read as last
                   fetched). --card wins over both. With the bound cards left, --closes needs --card
  --reason TEXT    why the change is no card's work (with --card none)
  --prepare        stop ready for a person, whatever land.autonomy says
  --confirm        a person at a terminal types the change's number to merge it; the policy and
                   checks are judged again after the number is typed. Refused in a process
                   started under jst test, jst review, jst land or jst batch
  --plan           print the plan and stop
  --timeout S      seconds to wait for the checks (github.wait.timeout_seconds, else 1800)
  --interval S     seconds between looks (github.wait.interval_seconds, else 20)
  --lines N        log lines shown per failed check (github.wait.log_lines, else 25)

  status           where this branch and its change request stand
  find             one change request by head branch or search text; none found is exit 1

When the branch is bound to cards, or one of the two flags is given, and the base has a cards
section, standard output says which bound cards this call takes into the description:
"bound cards: ID, ID (policy at COMMIT)", or "bound cards: none (policy at COMMIT)". The line comes
with the plan, and again at the end when a change request is open, naming then only the cards its
description holds. When the policy cannot be read there is no line: a call that would take the bound
cards is refused, and any other goes on.

The last line on standard error is "jst land: STATE".
exit: 0 landed (merged; with --confirm on a base with a merge queue, merged by the host's queue
within the wait), or planned (--plan); 1 refused (a required check failed or was cancelled, a draft,
a conflict, --confirm from inside a run, an operation the host does not offer, no passing jst test changed for the head and base); 2 invalid (usage, configuration, no account, no
land section); 3 pending (checks or the queue still pending at the deadline); 4 moved (the head, the
base, the test merge or the description moved: run it again); 5 unexpected (a host answer jackstay
does not expect); 6 ready for a person (also every change on a base that requires the host's merge
queue).

example: jst land --title 'Fix the parser' --card W-012
`
