---
about: "A `#` entry without `.git` must be refused before the provider shorthand, which would otherwise read `github.com/owner/repo#x` as a repository named `repo#x`"
saw:
  - source/toolkit/internal/stack/parser.go
  - source/toolkit/internal/stack/tests/parser_test.go
---

`parseRemoteRef` in `source/toolkit/internal/stack/parser.go` (`parseRemoteRef`, `isCatalogRef`) claims `#` as the catalog mark only when the entry is neither a local path (`./`, `/`) nor a long form with `.git/` before its first `#`; those two take `#` as part of the path. Every other entry containing `#` goes to `expandCatalogRef`, which refuses whatever is not `<repo>.git#<name>`.

The refusal has to happen before `inferProviderURL` (`source/toolkit/internal/stack/parser.go`) is reached. That function accepts any repo segment that does not end in `.git`, so `github.com/owner/repo#x` would become the URL `github.com/owner/repo#x.git` and the entry would resolve to a repository that does not exist. Gating the catalog branch on "the part before `#` ends in `.git`" looks equivalent and loses the refusal for exactly this shape. `TestParse_HashAfterAProviderRepositoryWithoutGitIsRefused` in `source/toolkit/internal/stack/tests/parser_test.go` pins it.
