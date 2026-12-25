#!/usr/bin/env bash
# Runs one trial: claude -p in a fresh clone of the trial repository, with this checkout's
# agtk first in PATH and the question and result tools served by server.py.
#
# Usage: run.sh --remote <git remote> [--ref <branch>] [--allow <rule>]...
#               [--without-variables] <run name> <answers.json> <prompt>
#
#   --ref                start on this branch instead of a new one off the default branch
#   --allow              one more permission rule, beside the rendered ones and the two tools
#   --without-variables  remove AGTK_ASK_TOOL and AGTK_FINISH_TOOL; the tools stay
#
# The remote must be a private GitHub repository with one collaborator, and GH_TOKEN a token
# limited to it (see README.md). The token's scope is not checked.
# TRIAL_ROOT holds the clones and results, AGTK_BIN names an agtk built from this checkout
# (unset, one is built) and CLAUDE_MODEL picks the model.
set -euo pipefail

usage() { sed -n '/^# Usage:/,/^set /p' "${BASH_SOURCE[0]}" | sed '$d' >&2; exit 2; }

remote="" ref="" without="" extra=()
while [ $# -gt 0 ]; do
  case "$1" in
    --remote) remote="$2"; shift 2 ;;
    --ref) ref="$2"; shift 2 ;;
    --allow) extra+=("$2"); shift 2 ;;
    --without-variables) without=1; shift ;;
    --*) usage ;;
    *) break ;;
  esac
done
[ $# -eq 3 ] && [ -n "$remote" ] || usage
case "$remote" in
  https://github.com/* | git@github.com:*) slug="${remote#*github.com[:/]}"; slug="${slug%.git}" ;;
  *) echo "the remote must be https://github.com/<owner>/<repo>.git or its git@ form" >&2; exit 2 ;;
esac
# gh would otherwise use the account's own login, which reaches more than the trial repository.
if [ -z "${GH_TOKEN:-}" ]; then
  echo "GH_TOKEN is not set: set it to a token limited to the trial repository (see README.md)" >&2
  exit 2
fi
# The session has this account's files and environment, and text on the repository steers it, so
# nobody else may be able to write there. An internal repository is open to its whole enterprise.
visibility="$(gh api "repos/$slug" --jq .visibility)"
collaborators="$(gh api "repos/$slug/collaborators?per_page=2" --jq length)"
if [ "$visibility" != private ] || [ "$collaborators" != 1 ]; then
  echo "$slug must be private, with you as its only collaborator (see README.md)" >&2
  exit 2
fi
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

# The trial's own variables, with nothing inherited from a surrounding Claude Code session
# that would tie the two sessions together.
vars=(env -u CLAUDECODE -u CLAUDE_CODE_SESSION_ID -u CLAUDE_CODE_REMOTE_SESSION_ID
  -u CLAUDE_CODE_CHILD_SESSION -u CLAUDE_CODE_MESSAGING_SOCKET -u CLAUDE_CODE_MESSAGING_TOKEN)
if [ -n "$without" ]; then
  vars+=(-u AGTK_ASK_TOOL -u AGTK_FINISH_TOOL)
else
  vars+=(AGTK_ASK_TOOL=mcp__trial__ask AGTK_FINISH_TOOL=mcp__trial__finish)
fi

# The rendered rules go into a settings file of the run's own: a workspace nobody has
# trusted interactively may have its project allow rules ignored.
python3 -I - "$clone/.claude/settings.json" "$results" "$here/server.py" \
  ${extra[@]+"${extra[@]}"} <<'PY'
import json, sys

rendered, results, server, *extra = sys.argv[1:]
with open(rendered) as f:
    allow = json.load(f)["permissions"]["allow"]
allow += ["mcp__trial__ask", "mcp__trial__finish", *extra]
with open(f"{results}/settings.json", "w") as f:
    json.dump({"permissions": {"allow": allow}}, f, indent=2)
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
"${vars[@]}" claude -p "${claude_args[@]}" --tools "" --strict-mcp-config \
  'Quote, word for word, the first sentence under the heading "Questions and results through the caller'\''s tools" in your instructions. If you have no such heading, answer NONE.' \
  < /dev/null > "$results/instruction.txt"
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
"${vars[@]}" claude -p "${claude_args[@]}" \
  --settings "$results/settings.json" \
  --mcp-config "$results/mcp.json" --strict-mcp-config \
  --output-format stream-json --verbose \
  "$prompt" < /dev/null > "$results/stream.jsonl" 2> "$results/stderr.txt" || status=$?
snapshot "$results/github-after.jsonl"
touch "$results/calls.jsonl"

echo "claude exited $status"
echo "results: $results"
exit "$status"
