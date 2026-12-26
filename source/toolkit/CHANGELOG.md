# Changelog

## v0.36.0 - 2026-12-26

### Features

- **review:** judge a finding that yields nothing by its gap (#722) (fd04daa)
- **skills:** let implement-backlog-item build on and join a feature stack (#721) (843561a)
- **review:** take a stacked review's rules from the branch the stack lands on (#717) (7718932)
- **skills:** ask and report through the tools the caller names (#504) (5710ccc)

## v0.35.0 - 2026-12-25

### Breaking changes

- **review:** share the pull request loop's state, redesign a failing fix and ask the owner what is left (#491) (4ad74bb)
- **review:** weigh whether a finding is worth fixing, and keep a rejected report correctable (#482) (9c2445c)

### Features

- **review:** have agents and reviews read a repository's threat model, architecture and design documents (#498) (76cf4ca)
- **skills:** add repo-code-review, a resumable review of a whole repository (#497) (40f6961)
- **backlog:** let the factory queue and verify items in cloud sessions (#488) (29a293d)
- **code-review:** record every finding a review still reports (#481) (6b9e5c5)
- **code-review:** a capped phase still finishes its replies (#467) (b1dd083)
- **usage:** add agtk monitor to start and stop the collector (#465) (cdc6784)
- **review:** review on Claude Opus 5.6 through the opus alias (#468) (cfc544d)

### Fixes

- **review:** give a model run only the files and variables it needs (#501) (ee296ae)
- **usage:** serve callers waiting for the state lock in order (#492) (82e9724)
- **skills:** run the backlog flow over REST where GraphQL is refused (#489) (797619e)

### Other changes

- **usage:** wait for the Sender to take a batch off the Outbox before counting rows (#484) (5cec2d6)

## v0.34.0 - 2026-12-21

### Breaking changes

- **instructions:** merge and trim the default instructions (#463) (f250af6)
- **usage:** key the ingest contract and outbox on request_id and remove the transcript parser (#460) (221484b)

### Features

- **usage:** add the collector's loopback receiver (#461) (f0ae9c4)

## v0.33.0 - 2026-12-20

### Breaking changes

- **review:** remove the deprecated triage aliases and the initialize alias (#427) (208af3c)

### Features

- **review:** keep defenses proportionate to what an attacker gains (#456) (4c7d1bd)
- **release:** release with toleo and render install.sh, goreleaser and completion from the update library (#455) (9c95b66)
- **stacks:** add a lean stack the default stack extends (#439) (516817c)
- **render:** resolve a --with URL live and confirm the code it adds (#432) (9079c7f)
- **usage:** obtain the ingest token with a device-flow login (#430) (df4b085)
- **render:** render a local stack for one run with --with (#424) (503bb79)

### Fixes

- **skills:** run the diagram check's npm install from inside its directory (#442) (bdfcc79)

### Other changes

- **deps:** bump golang.org/x/sys from 0.50.0 to 0.51.0 in /source/toolkit (#436) (3c0cf84)
- **deps:** bump go.vipengele.org/update from 0.2.0 to 0.2.1 in /source/toolkit (#437) (380834f)
- **deps:** bump go.vipengele.org/cli/spec from 0.3.0 to 0.3.1 in /source/toolkit (#435) (c4b75ef)
- **deps:** bump mvdan.cc/sh/v3 from 3.14.1 to 3.15.0 in /source/toolkit (#434) (8e0f7e1)
