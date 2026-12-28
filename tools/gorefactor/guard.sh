#!/bin/bash
# A PreToolUse hook: passes the call to go-refactor-mcp's read-guard or
# write-guard, which refuses it if it reads or changes Go other than through
# the gorefactor tools.
#   guard.sh read-guard|write-guard [plugin]
here=$(cd "$(dirname "$0")" && pwd)

if [ "${2:-}" = plugin ]; then
  "$here/applies.sh" || exit 0
fi

call=$(cat)
case $call in
  *.go*) ;;
  *) exit 0 ;; # names no Go file, so there is nothing to judge
esac

if ! out=$(printf '%s' "$call" | "$here/run.sh" "$1" 2>/dev/null); then
  # Exit status 2 refuses the call. Any other failure would let it through.
  echo "$1 could not be installed or run, so calls that name Go files are refused. To see why, run: $here/run.sh $1 </dev/null" >&2
  exit 2
fi
printf '%s\n' "$out"
