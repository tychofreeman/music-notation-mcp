#!/bin/bash
# Succeeds if the plugin should act in this session. The plugin is installed
# for a whole claude.ai account, so it must stay out of other projects, and out
# of sessions that already run the hooks in this repository's own settings.
root=${CLAUDE_PROJECT_DIR:-$PWD}
[ "${CLAUDE_CODE_REMOTE:-}" = true ] || exit 1
grep -qs guard.sh "$root/.claude/settings.json" && exit 1

# A project's cloud threads start in the folder that holds the clones.
grep -qs '"gorefactor"' "$root"/*/.mcp.json
