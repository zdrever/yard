#!/bin/sh
# yard attention hook.
#
# The Claude Code session registry only distinguishes idle/busy/shell, so a
# session parked on a permission prompt looks identical to one that has
# finished. This hook records the difference: Notification raises a flag,
# UserPromptSubmit and Stop clear it.
#
# Wire it up in ~/.claude/settings.json:
#
#   "hooks": {
#     "Notification":      [{"hooks": [{"type": "command",
#                            "command": "sh ~/.claude/hooks/attention.sh raise"}]}],
#     "UserPromptSubmit":  [{"hooks": [{"type": "command",
#                            "command": "sh ~/.claude/hooks/attention.sh clear"}]}],
#     "Stop":              [{"hooks": [{"type": "command",
#                            "command": "sh ~/.claude/hooks/attention.sh clear"}]}]
#   }
#
# Hook payloads arrive as JSON on stdin. A hook must stay quiet and must exit
# 0 — anything else surfaces in the session it is firing for.

set -u

action="${1:-raise}"
dir="${HOME}/.claude/attention"

payload=$(cat 2>/dev/null || true)

session_id=$(printf '%s' "$payload" | jq -r '.session_id // empty' 2>/dev/null || true)
[ -n "$session_id" ] || exit 0

file="${dir}/${session_id}.json"

case "$action" in
  clear)
    rm -f "$file"
    ;;
  raise)
    mkdir -p "$dir" 2>/dev/null || exit 0
    cwd=$(printf '%s' "$payload" | jq -r '.cwd // empty' 2>/dev/null || true)
    message=$(printf '%s' "$payload" | jq -r '.message // empty' 2>/dev/null || true)
    now=$(($(date +%s) * 1000))

    # Write via a temp file so yard never reads a half-written record.
    tmp="${file}.$$"
    jq -n \
      --arg sessionId "$session_id" \
      --arg cwd "$cwd" \
      --arg message "$message" \
      --argjson at "$now" \
      '{sessionId: $sessionId, cwd: $cwd, message: $message, at: $at}' \
      >"$tmp" 2>/dev/null && mv -f "$tmp" "$file" || rm -f "$tmp"
    ;;
esac

exit 0
