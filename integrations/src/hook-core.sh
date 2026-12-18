# open-write hook core, inlined into each agent's hook script by scripts/sync-integrations.sh.
# Before calling ow_detect set: OW_PAYLOAD (the hook's stdin), OW_NAME_KEY (an ERE for the
# tool-name key, quotes included), OW_WRITE_TOOLS and OW_SHELL_TOOLS (ERE alternations of tool names).
# A hook built on this never blocks a tool call: it always exits 0.

ow_tool_is() { printf '%s' "$OW_PAYLOAD" | grep -Eq "$OW_NAME_KEY *: *\"($1)\""; }

# ow_detect succeeds when the payload is a file write that does not already use open-write.
ow_detect() {
  if ow_tool_is "$OW_WRITE_TOOLS"; then
    return 0
  elif ow_tool_is "$OW_SHELL_TOOLS"; then
    # Ignore harmless redirects, then look for file-writing shell idioms.
    cleaned=$(printf '%s' "$OW_PAYLOAD" | sed -e 's#/dev/null##g' -e 's#[0-9]*>&[0-9-]*##g')
    printf '%s' "$cleaned" | grep -q 'open-write' && return 1 # already using it
    printf '%s' "$cleaned" | grep -Eq 'sed +(-[A-Za-z]*i|--in-place)|[ |;&]tee( |$)|cat +>|<<-? *[\\"'"'"']?[A-Za-z_]|(echo|printf)[^|;&]*>>? *[^ &>]' && return 0
  fi
  return 1
}

# ow_message prints the reminder (no double quotes or backslashes, so it is safe inside JSON).
ow_message() {
  if [ -x "$HOME/.local/bin/open-write" ] || command -v open-write >/dev/null 2>&1; then
    printf '%s' 'This repo changes files with open-write, not the Write or Edit tools, sed -i, tee, cat > or heredocs. Use: open-write apply (batch JSON on stdin), or create, overwrite, replace, append PATH. Run open-write help for the full surface. Reading stays with cat and rg.'
  else
    printf '%s' 'This repo prefers open-write for file changes, but it is not installed (looked in PATH and ~/.local/bin). Install it from https://github.com/spekGod/open-write/releases, or carry on with normal tools.'
  fi
}
