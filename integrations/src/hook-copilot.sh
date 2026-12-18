# Copilot postToolUse hook (camelCase payload): preToolUse cannot carry context, so the reminder follows a
# raw write instead of preceding it. It never blocks: it always exits 0.
OW_PAYLOAD=$(cat)
OW_NAME_KEY='"toolName"'
OW_WRITE_TOOLS='edit|create|apply_patch|str_replace_editor'
OW_SHELL_TOOLS='bash'

ow_detect || exit 0
printf '{"additionalContext":"%s"}\n' "$(ow_message)"
exit 0
