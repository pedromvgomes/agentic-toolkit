# Changelog

## v0.37.0 - 2026-12-30

### Breaking changes

- **render:** refuse local files git does not track (#744) (d5f7549)

### Features

- **code-review:** let an agent raise the pass cap on its owner's word (#763) (8442dbb)
- **stacks:** measure onboarded repos with an opt-in usage stack (#761) (ab0544b)
- **monitor:** say why a session shows no data with agtk monitor status (#760) (2fc7f29)
- **monitor:** turn on claude code telemetry with agtk monitor init (#751) (cb96db0)
- **usage:** register the sessions agtk starts and report submitted prompts (#743) (eb44f3b)
- **code-review:** ask the owner on the pull request when the pass cap is reached (#747) (4df8640)
- **code-review:** let an owner's acceptance stand for the rest of the phase (#748) (db71818)
- **session:** give a session its id and register it with the collector (#730) (7e495fa)
- **usage:** attribute rows to the skill that caused them in the collector (#728) (731b756)

### Fixes

- **backlog:** keep the label sync plan and prompt on stderr (#750) (a024636)
- **cli:** end the manifest commands at the first interrupt (#756) (e74e9bf)
- **guard:** find a footer wherever a publishing command takes its text from (#755) (5c1f3a3)
- **code-review:** keep an owner's stop, and give every rewritten review step a way on (#754) (748f58c)
- **render:** keep user text around the managed region, and let a path change kind (#753) (06d37f3)
- **sync:** preview without writing, and re-lock when a local stack changes (#752) (95c956a)
- **sourcestore:** resolve, pin and fetch sources exactly (#749) (91fd9c1)
- **codex:** render agents, skills and instructions as Codex reads them (#742) (d2728c4)
- **codex:** render models and variables Codex can use (#739) (97cceab)
- **cli:** follow no committed link out of the project (#738) (c4f63df)
- **skills:** fix every lydite comment without replying to it (#736) (81ef795)
- **render:** keep scripts executable and never write through a committed link (#731) (0862e95)
- **render:** make the Claude dry run match its render and state who owns a rendered key (#729) (98f9863)

### Other changes

- **lint:** fix golangci-lint findings and run go vet once (#770) (3146c8f)
- **release:** source/toolkit@v0.37.0 (#759) (6e74ee9)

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
