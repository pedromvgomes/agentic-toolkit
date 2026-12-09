# What the credential needs

The detail behind `SKILL.md` "Identity and credential". The identity and trust rules stay there.

The credential needs:

- **write access** to the repository, for pushing fix commits, commenting, `/lydite clear` (lydite
  answers it only from an account that can push) and merging;
- **the `workflow` scope**, for any pull request that touches `.github/workflows/`: GitHub refuses
  both a push and a merge that change a GitHub Actions workflow file without it, and a merge of
  the base into such a branch carries the base's workflow changes too.

The skill carries no permission pre-approvals of its own. Every command it runs is allowed, or
asked about, the way the session treats any other command.
