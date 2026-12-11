<!--
The issue body of a Feature. The issue's title is the one line saying what the product does after
this Feature. Everything in this comment and the guidance under each heading is for the writer:
replace it, and leave none of it in the issue.

A Feature is detailed for people, not for implementers. It names no files, no tasks and no code:
those belong to its backlog items, and depend on the code as it stands when each is built.
-->

## Summary

The goal, the changes and the risks of this Feature alone, short enough to read in two to three
minutes. Written for a Feature's reader: what the product does and what could go wrong in
delivering it, not a copy of the Initiative's summary or of the items' goals. When a diagram earns
its place (`issue-diagrams` decides), it goes here.

## Behaviour

What the product does that it did not do before, in terms of who does what and what they see. One
behaviour: a Feature that needs "and" between two unrelated behaviours is two Features.

## Who it is for and why

The person this serves and the problem it solves for them, in a few sentences.

## Acceptance criteria

Each a statement a person can check against the finished product without reading the code.

- <what is true when this works, in the user's terms>
- <what happens on the unhappy path>

## Out of scope

What this Feature deliberately does not do, so an implementer does not drift into it.

## Screens

Omit when the Feature touches no screen. One entry per screen, each with what it must show and its
mockup. The image is a permalink pinned to a commit on the `mockups` branch, so it shows the same
picture to everyone for as long as the body says it does; the Penpot link is the editable source
and is never authoritative.

### <screen name>

What the screen must show and what a person can do on it.

![<screen name>: <what it shows, as alt text>](https://github.com/<owner>/<repo>/blob/<sha>/<feature-dir>/<screen>.png?raw=true)

Editable source: <Penpot link>

## Decisions

Choices the plan settled that a later reader would otherwise reopen, each with its reason. Point at
an ADR rather than restating one.
