#!/bin/bash
# Runs one of go-refactor-mcp's commands, installing it first if it is missing:
#   run.sh refactor inspect file=core/plan.go
set -euo pipefail

tool=$1
shift

# Claude's cloud containers have ~/.local/bin on the PATH but not Go's own
# bin folder, so installing there makes a plain "refactor" work.
if [ "${CLAUDE_CODE_REMOTE:-}" = true ]; then
  export GOBIN="$HOME/.local/bin"
fi
bin=${GOBIN:-$(go env GOBIN)}
bin=${bin:-$(go env GOPATH)/bin}
export PATH="$PATH:$bin"

if ! command -v "$tool" >/dev/null; then
  echo "Installing $tool. This can take a few minutes the first time." >&2
  go install "github.com/tychofreeman/go-refactor-mcp/cmd/$tool@latest" >&2
fi
exec "$tool" "$@"
