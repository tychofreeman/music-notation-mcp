#!/bin/bash
# A SessionStart hook for the plugin: installs the tools in the background.
here=$(cd "$(dirname "$0")" && pwd)
"$here/applies.sh" || exit 0
for tool in read-guard write-guard; do
  "$here/run.sh" "$tool" </dev/null
done
"$here/run.sh" refactor -version
