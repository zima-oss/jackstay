package testcache

// help is `jst cache --help`.
const help = usage + `

What the test cache and the run-state folders under the cache root hold (JACKSTAY_CACHE, else
~/.jackstay/cache). A run never needs this command: the cache bounds itself on each write.
  show          the cache root, and the files and bytes of test/ by kind and of each project's
                run-state/ folders
  show HASH     what is stored for a hash: the entry (outcome, run, head, times and the material the
                hash covered, with its inputs summarised) and its failure marker
  prune         remove test/ entries untouched for 30 days, failure markers past their life and
                leftovers of unfinished writes; remove run-state/ folders untouched for 30 days, then
                the oldest of a project that holds over 2 GiB. A folder with a live owner is kept.
  --json        as JSON

exit: 0 done; 1 no entry or marker for HASH, or part of a prune or a size could not be done; 2 the
request or the cache root cannot be used.

example: jst cache show
`
