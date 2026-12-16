package check

// help is `jst check --help`.
const help = `usage: jst check [DIR]
       jst check --effective [--origins] [DIR]
       jst check --preset NAME|list

Names every problem of every section, and warnings for the test section. DIR defaults to the
working folder. The file is judged with its ` + "`extends`" + ` applied: the presets and local files it
names, in order, then the file itself.

  --effective    print the usable file with its extends applied, as JSON
  --origins      with --effective: each value's key and where it came from (a preset, a local
                 file, or jackstay.json), one per line
  --preset NAME  print the text of a preset jackstay ships (jackstay:build/node@1); list names them

exit: 0 usable (perhaps with warnings), or printed; 2 a problem, no jackstay.json, or no such preset.

example: jst check --effective --origins
`
