# Security Policy

## Supported versions

Ticket supports the current stable server, CLI, and Go module release. The
current iOS build is supported against that server release. Security fixes land
on `main` and are published in a new stable release. Older releases, including
`v0.1.1028`, should be upgraded. [Current release](https://github.com/simonski/ticket/releases/latest)

The project maintainer owns vulnerability triage and emergency releases. If a
backup maintainer has been assigned, record the handoff in the private advisory.
See the [maintenance and compatibility runbook](../docs/HOMEBREW_TAP_SETUP.md#security-maintenance).

## Reporting a vulnerability

Please do **not** open public GitHub issues for suspected security problems.

Instead, report vulnerabilities privately using GitHub Security Advisories for
this repository. Include:

- a clear description of the issue
- affected versions or commit range, if known
- reproduction steps or a proof of concept
- the impact you believe the issue has
- any suggested mitigation or fix, if available

You can also include whether you would like public credit after the issue is
resolved.

## What to expect

After a report is received, the maintainer will aim to:

1. acknowledge the report
2. validate the issue and assess impact
3. prepare and publish a fix
4. disclose the issue responsibly once users have a path to update

Please keep reports private until a fix or mitigation has been released.
