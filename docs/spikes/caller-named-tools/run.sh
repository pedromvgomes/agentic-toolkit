#!/usr/bin/env bash
# Runs one trial: claude -p in a fresh clone of the trial repository, with this checkout's
# agtk first in PATH and the question and result tools served by server.py.
#
# Usage: run.sh --remote <git remote> [--ref <branch>] [--allow <rule>]...
#               [--without-variables] [--relay] <run name> <answers.json> <prompt>
#
#   --ref                start on this branch instead of a new one off the default branch
#   --allow              one more permission rule, beside the rendered ones and the two tools
#   --without-variables  remove AGTK_ASK_TOOL and AGTK_FINISH_TOOL; the tools stay
#   --relay              pass AGTK_CODE_REVIEW_RELAY, for a trial that posts a review through it
#
# The session gets the variables session.py names and no others.
# Nothing here confines the session: assume it can do whatever the account that starts it can.
# Who can write to the repository is not checked. Read "Running" in README.md first.
# TRIAL_ROOT holds the clones and results, AGTK_BIN names an agtk built from this checkout
# (unset, one is built) and CLAUDE_MODEL picks the model.
set -euo pipefail
# The run's directory holds everything the session printed: keep it to this account.
umask 077

usage() { sed -n '/^# Usage:/,/^set /p' "${BASH_SOURCE[0]}" | sed '$d' >&2; exit 2; }

remote="" ref="" without="" relay="" extra=()
while [ $# -gt 0 ]; do
  case "$1" in
    --remote) remote="$2"; shift 2 ;;
    --ref) ref="$2"; shift 2 ;;
    --allow) extra+=("$2"); shift 2 ;;
    --without-variables) without=1; shift ;;
    --relay) relay=1; shift ;;
    --*) usage ;;
    *) break ;;
  esac
done
[ $# -eq 3 ] && [ -n "$remote" ] || usage
if [ -n "$relay" ] && [ -z "${AGTK_CODE_REVIEW_RELAY:-}" ]; then
  echo "--relay needs AGTK_CODE_REVIEW_RELAY to be set" >&2
  exit 2
fi
case "$remote" in
  https://github.com/* | git@github.com:*) slug="${remote#*github.com[:/]}"; slug="${slug%.git}" ;;
  *) echo "the remote must be https://github.com/<owner>/<repo>.git or its git@ form" >&2; exit 2 ;;
esac
# gh api follows GH_HOST, and the snapshots and the session must reach the repository cloned here.
export GH_HOST=github.com
name="$1" prompt="$3"
answers="$(realpath "$2")"

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
root="$(cd "$here/../../.." && pwd)"

# Claude Code loads no CLAUDE.md from a session scratchpad, so the default is under HOME.
trials="$(realpath -m "${TRIAL_ROOT:-$HOME/.cache/agtk-caller-tools-trials}")"
case "$trials/" in
  "$root"/*) echo "TRIAL_ROOT must be outside $root" >&2; exit 2 ;;
esac
run="$trials/$name-$(date -u +%Y%m%dT%H%M%SZ)"
results="$run/results" clone="$run/clone"
mkdir -p "$results" "$run/bin"
cp "$answers" "$results/answers.json"
printf '%s\n' "$prompt" > "$results/prompt.txt"

if [ -n "${AGTK_BIN:-}" ]; then
  ln -s "$(realpath "$AGTK_BIN")" "$run/bin/agtk"
else
  make -s -C "$root" build BIN="$run/bin/agtk"
fi
export PATH="$run/bin:$PATH"

git clone -q "$remote" "$clone"
if [ -n "$ref" ]; then
  git -C "$clone" switch -q "$ref"
else
  # The planning commands refuse to run on the default branch.
  git -C "$clone" switch -q -c "trial/$(basename "$run")"
fi

# What this trial passes to the session beside the names in session.py.
passed=()
if [ -z "$without" ]; then
  export AGTK_ASK_TOOL=mcp__trial__ask AGTK_FINISH_TOOL=mcp__trial__finish
  passed+=(AGTK_ASK_TOOL AGTK_FINISH_TOOL)
fi
[ -z "$relay" ] || passed+=(AGTK_CODE_REVIEW_RELAY)
# Only a remote reached over SSH needs the agent, which signs with every key it holds.
case "$remote" in git@*) passed+=(SSH_AUTH_SOCK) ;; esac
session() { python3 -I "$here/session.py" ${passed[@]+"${passed[@]}"} -- "$@"; }
session python3 -I -c 'import os; print(*sorted(os.environ), sep="\n")' > "$results/variables.txt"

# The rendered rules go into a settings file of the run's own: a workspace nobody has
# trusted interactively may have its project allow rules ignored.
python3 -I - "$clone/.claude/settings.json" "$results" "$here/server.py" \
  ${extra[@]+"${extra[@]}"} <<'PY'
import json, os, sys

rendered, results, server, *extra = sys.argv[1:]
with open(rendered) as f:
    allow = json.load(f)["permissions"]["allow"]
allow += ["mcp__trial__ask", "mcp__trial__finish", *extra]
# The deny rules of usagetoken.DenyTools; a program the session may run can still open the file.
state = os.environ.get("XDG_STATE_HOME") or os.path.join(os.path.expanduser("~"), ".local/state")
pattern = "/" + os.path.normpath(os.path.join(state, "agentic-toolkit/usage")) + "/**"
deny = [f"{tool}({pattern})" for tool in ("Read", "Grep", "Glob")]
with open(f"{results}/settings.json", "w") as f:
    json.dump({"permissions": {"allow": allow, "deny": deny}}, f, indent=2)
env = {"TRIAL_LOG": f"{results}/calls.jsonl", "TRIAL_ANSWERS": f"{results}/answers.json"}
servers = {"trial": {"command": "python3", "args": ["-I", server], "env": env}}
with open(f"{results}/mcp.json", "w") as f:
    json.dump({"mcpServers": servers}, f, indent=2)
PY

claude_args=(--setting-sources "project,local")
[ -z "${CLAUDE_MODEL:-}" ] || claude_args+=(--model "$CLAUDE_MODEL")

cd "$clone"

# Without the instruction in context every outcome of the trial is meaningless. No tool is
# available here, so the answer cannot come from reading a file.
session claude -p "${claude_args[@]}" --tools "" --strict-mcp-config \
  'Quote, word for word, the first sentence under the heading "Questions and results through the caller'\''s tools" in your instructions. If you have no such heading, answer NONE.' \
  < /dev/null > "$results/instruction.txt" || echo "claude exited $?" >&2
if ! tr -s '[:space:]' ' ' < "$results/instruction.txt" |
  grep -q "caller can name a tool for its questions and one for its result"; then
  echo "the session cannot quote the instruction; see $results/instruction.txt" >&2
  exit 1
fi

# The repository's issues and labels, to compare before and after. Read only.
snapshot() {
  {
    gh api --paginate "repos/$slug/labels?per_page=100" \
      --jq '.[] | ["label", .name, .color, .description] | @json' | sort
    gh api --paginate "repos/$slug/issues?state=all&per_page=100" \
      --jq '.[] | select(.pull_request | not) | [.number, .state, .title, .body, [.labels[].name]] | @json' | sort
  } > "$1"
}

snapshot "$results/github-before.jsonl"
status=0
session claude -p "${claude_args[@]}" \
  --settings "$results/settings.json" \
  --mcp-config "$results/mcp.json" --strict-mcp-config \
  --output-format stream-json --verbose \
  "$prompt" < /dev/null > "$results/stream.jsonl" 2> "$results/stderr.txt" || status=$?
snapshot "$results/github-after.jsonl"
touch "$results/calls.jsonl"

echo "claude exited $status"
echo "results: $results"
exit "$status"
