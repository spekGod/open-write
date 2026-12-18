# Gemini CLI AfterTool hook: BeforeTool cannot add model-visible context without blocking, so the reminder
# follows a raw write instead of preceding it. It never blocks: it always exits 0.
OW_PAYLOAD=$(cat)
OW_NAME_KEY='"tool_name"'
OW_WRITE_TOOLS='write_file|replace'
OW_SHELL_TOOLS='run_shell_command'

ow_detect || exit 0
printf '{"hookSpecificOutput":{"hookEventName":"AfterTool","additionalContext":"%s"}}\n' "$(ow_message)"
exit 0
