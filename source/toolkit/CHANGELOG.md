# Changelog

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
