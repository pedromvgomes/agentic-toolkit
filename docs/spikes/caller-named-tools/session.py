"""Replaces itself with a command that gets only the environment variables a trial needs.

Usage: session.py [<variable name>]... -- <command> [<argument>]...

A variable reaches the command when PASSED or an argument names it, so one nobody thought of
stays out. The values never enter an argument list, which other accounts can read.
"""

import os
import re
import signal
import sys

# Whole names. A prefix such as CLAUDE_, GO, NODE_ or AGTK_ also covers credentials no trial needs:
# CLAUDE_CODE_MESSAGING_TOKEN, GOOGLE_API_KEY, NODE_AUTH_TOKEN, AGTK_USAGE_TOKEN.
PASSED = """
PATH HOME USER LOGNAME SHELL LANG TERM TZ TMPDIR
XDG_CONFIG_HOME XDG_CACHE_HOME XDG_DATA_HOME XDG_STATE_HOME

HTTP_PROXY HTTPS_PROXY ALL_PROXY NO_PROXY http_proxy https_proxy all_proxy no_proxy
SSL_CERT_FILE SSL_CERT_DIR NODE_EXTRA_CA_CERTS NODE_OPTIONS

GOPATH GOROOT GOCACHE GOMODCACHE GOENV GOFLAGS GOPROXY GOSUMDB GOTOOLCHAIN

GIT_ASKPASS GIT_TERMINAL_PROMPT GIT_EDITOR GIT_SSL_CAINFO GIT_SSL_CAPATH
GIT_AUTHOR_NAME GIT_AUTHOR_EMAIL GIT_COMMITTER_NAME GIT_COMMITTER_EMAIL

GH_TOKEN GITHUB_TOKEN GH_HOST GH_CONFIG_DIR

ANTHROPIC_API_KEY ANTHROPIC_AUTH_TOKEN ANTHROPIC_BASE_URL ANTHROPIC_CUSTOM_HEADERS
CLAUDE_CODE_OAUTH_TOKEN CLAUDE_CONFIG_DIR
CLAUDE_CODE_REMOTE CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST CLAUDE_CODE_PROXY_RESOLVES_HOSTS
CODEX_HOME

AGTK_HOME AGTK_CLOUD AGTK_GH_USER AGTK_GH_EMAIL
""".split()

# Families whose names carry a number or a locale category.
PASSED_FAMILIES = re.compile(r"LC_[A-Z]+|GIT_CONFIG_(COUNT|(KEY|VALUE)_[0-9]+|GLOBAL|SYSTEM|NOSYSTEM)")

split = sys.argv.index("--")
names, command = {*PASSED, *sys.argv[1:split]}, sys.argv[split + 1 :]
env = {k: v for k, v in os.environ.items() if k in names or PASSED_FAMILIES.fullmatch(k)}

# Python ignores these signals, and an ignored signal stays ignored in the command.
for ignored in (signal.SIGPIPE, signal.SIGXFSZ):
    signal.signal(ignored, signal.SIG_DFL)
os.execvpe(command[0], command, env)
