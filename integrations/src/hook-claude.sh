# Claude Code PreToolUse hook: reminds the agent to change files with open-write. It never blocks: it always exits 0.
OW_PAYLOAD=$(cat)
OW_NAME_KEY='"tool_name"'
OW_WRITE_TOOLS='Write|Edit|MultiEdit|NotebookEdit'
OW_SHELL_TOOLS='Bash'

ow_detect || exit 0
printf '{"hookSpecificOutput":{"hookEventName":"PreToolUse","additionalContext":"%s"}}\n' "$(ow_message)"
exit 0
