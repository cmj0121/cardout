target="${CARDOUT_AGENTS_MD:-../AGENTS.md}"
[ -e "$target" ] || : > "$target"
if CARDOUT_DIR="$(pwd)" awk '
function block() {
  print "<!-- BEGIN CARDOUT -->"
  print "## CardOut"
  print ""
  print "For any CardOut work (the `cardout` MCP server, cards keyed `CO-<REPO-HASH>-<ID>`), read and follow"
  print "`" ENVIRON["CARDOUT_DIR"] "/AGENTS.md`. CardOut keeps this block: an update rewrites it."
  print "<!-- END CARDOUT -->"
  done = 1
}
$0 == "<!-- BEGIN CARDOUT -->" { if (done || skip) bad = 1; skip = 1; block(); next }
$0 == "<!-- END CARDOUT -->" { if (!skip) bad = 1; skip = 0; next }
skip { next }
{ print }
END {
  if (skip || bad) { print "cardout: unpaired CardOut markers in " FILENAME "; fix them by hand" > "/dev/stderr"; exit 1 }
  if (!done) { if (NR) print ""; block() }
}
' "$target" > "$target.cardout-tmp"; then
  cat "$target.cardout-tmp" > "$target"
  rm -f "$target.cardout-tmp"
else
  rm -f "$target.cardout-tmp"
  false
fi
