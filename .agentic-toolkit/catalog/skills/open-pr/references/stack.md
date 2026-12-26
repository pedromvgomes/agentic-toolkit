# Joining a stack

Puts pull request `$new` in the GitHub stack directly above pull request `$lower`, both in `$repo`
(`owner/repo`). `$new`'s base is `$lower`'s head branch. Running it for a pull request that is
already there changes nothing.

Shell variables do not survive between Bash calls, so write the values into each command.

## 1 — Read the stack

```bash
gh api repos/$repo/pulls/$lower --jq '.stack.number // 0'
```

`0` means `$lower` is in no stack. Otherwise, with that number as `$stack`, list its pull requests,
from the bottom to the top:

```bash
gh api repos/$repo/stacks/$stack --jq '[.pull_requests[].number]'
```

| What it shows | Do |
|---|---|
| `$lower` is in no stack | create one, `[$lower, $new]` |
| `$new` is directly after `$lower` | nothing: it has joined |
| `$lower` is last | add `$new` |
| any other pull request is directly after `$lower` | **stop**: a stack takes a pull request on top only |

## 2 — Write

Run the one that applies. `-F` sends each number as a JSON integer, which the API requires, and `-i`
prints the status line first.

```bash
# create
gh api -i repos/$repo/stacks -F "pull_requests[]=$lower" -F "pull_requests[]=$new"
# add
gh api -i repos/$repo/stacks/$stack/add -F "pull_requests[]=$new"
```

| Status line | Meaning | Do |
|---|---|---|
| 2xx | written | read the stack as in section 1, which must show `$new` directly after `$lower`; **stop** if it does not |
| 409 | somebody else is changing the stack | `sleep 10`, then start again at section 1, at most three times; after that, **stop** |
| 422 | the pull request does not fit the stack | **stop**, without a retry |
| anything else, or none | the write failed | **stop** |

## Stopping

A read that fails is a stop too. On any stop, leave `$new` open, start no review of it, and report:
its URL, that it could not be joined to the stack above `$lower`, that it is not reviewed, and the
status and message GitHub gave.
