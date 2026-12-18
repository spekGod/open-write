#!/bin/sh
# PreToolUse hook: reminds the agent to change files with open-write. It never blocks: it always exits 0.
in=$(cat)

if printf '%s' "$in" | grep -Eq '"tool_name" *: *"(Write|Edit|MultiEdit|NotebookEdit)"'; then
  :
elif printf '%s' "$in" | grep -Eq '"tool_name" *: *"Bash"'; then
  # Ignore harmless redirects, then look for file-writing shell idioms.
  cleaned=$(printf '%s' "$in" | sed -e 's#/dev/null##g' -e 's#[0-9]*>&[0-9-]*##g')
  printf '%s' "$cleaned" | grep -q 'open-write' && exit 0 # already using it
  printf '%s' "$cleaned" | grep -Eq 'sed +(-[A-Za-z]*i|--in-place)|[ |;&]tee( |$)|cat +>|<<-? *[\\"'"'"']?[A-Za-z_]|(echo|printf)[^|;&]*>>? *[^ &>]' || exit 0
else
  exit 0
fi

if [ -x "$HOME/.local/bin/open-write" ] || command -v open-write >/dev/null 2>&1; then
  msg='This repo changes files with open-write, not the Write or Edit tools, sed -i, tee, cat > or heredocs. Use: open-write apply (batch JSON on stdin), or create, overwrite, replace, append PATH. Run open-write help for the full surface. Reading stays with cat and rg.'
else
  msg='This repo prefers open-write for file changes, but it is not installed (looked in PATH and ~/.local/bin). Install it from https://github.com/spekGod/open-write/releases, or carry on with normal tools.'
fi
printf '{"hookSpecificOutput":{"hookEventName":"PreToolUse","additionalContext":"%s"}}\n' "$msg"
exit 0
