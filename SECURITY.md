# Security and CVE management

## Primer

- **Scan every pull request and release.** Check resolved dependencies in CI and scan the exact artifacts you publish or deploy.
- **Rescan daily.** Check deployed artifacts and supported releases against fresh advisory data, even when the code and builds are unchanged. Recheck affected inventory as soon as a relevant urgent advisory arrives.
- **Prioritize real exposure.** Assign an owner and assess known exploitation, reachability, and impact before setting a deadline.
- **Patch on a weekly rhythm and keep an emergency path.** Contain urgent exposure immediately. Verify the fix in production or in the release users can install.
- **Test and revise the process.** Review coverage and exceptions quarterly. Give protocol changes a migration plan, a secure rollback path, and a retirement date.

## When to scan and patch

Use this cadence as a starting point for libraries, applications, and services. Tighten it for high-exposure or high-impact systems and follow any stricter obligations. Assign a primary owner and a backup for alerts and emergency changes. [NIST Secure Software Development Framework](https://csrc.nist.gov/pubs/sp/800/218/final)

| When | What to do |
| --- | --- |
| Every pull request | Check resolved dependencies, including transitive dependencies, and flag newly introduced findings. Include changes to the toolchain and build or deployment inputs. |
| Before every release or deployment | Scan the exact packages, binaries, images, or other artifacts being shipped, including each supported platform variant. Refresh stale results before promotion and attach the inventory and scan result to the release. |
| Daily | Refresh advisory data and scan or rematch the inventory of deployed versions and supported releases. Alert an owner when scans fail, data goes stale, or coverage is incomplete. |
| On a relevant urgent advisory or evidence of exploitation | Check affected inventory immediately, open an incident when compromise is suspected, and use the emergency change path to contain exposure and apply the fix. |
| Weekly | Review the queue, apply routine updates that meet their deadlines, and follow up on exceptions and pending rollouts. |
| Quarterly and after a serious finding, incident, or near miss | Review scan coverage, response times, exceptions, and whether the controls worked. Update the workflow and exercise the emergency path. |

## Set up detection

1. **Inventory what you build, release, and run.** Record resolved versions, dependency source, and an immutable artifact identifier such as a digest. Include direct and transitive dependencies, vendored code, toolchains, base images and OS packages, and build or CI dependencies. Map each supported release and deployed artifact to an owner. Generate a software bill of materials (SBOM) from each build or finished artifact and verify that it represents what actually ships. For a library, include the supported versions and any bundled components. [CISA guidance on SBOM management](https://www.cisa.gov/sites/default/files/2024-08/ESF_SECURING_THE_SOFTWARE_SUPPLY_CHAIN%20RECOMMENDED%20PRACTICES%20FOR%20MANAGING%20OPEN%20SOURCE%20SOFTWARE%20AND%20SOFTWARE%20BILL%20OF%20MATERIALS_508.pdf)
2. **Choose scanners and advisory feeds for each ecosystem.** Use an ecosystem-aware dependency scanner and add an artifact or OS package scanner where needed. Match against public sources such as OSV and NVD, and subscribe to relevant upstream, vendor, and distribution advisories. Keep advisories with ecosystem-specific IDs even if a CVE has yet to be assigned. Correlate aliases, and use the relevant vendor’s affected-version and backport guidance when validating a match. [Open Source Vulnerabilities database](https://osv.dev/) · [NIST National Vulnerability Database](https://nvd.nist.gov/)
3. **Wire scans into CI and an independent schedule.** Run the pull request and release checks in CI. Schedule rescans of deployed and supported artifacts separately so they continue when no one ships code. Retain the scanner version, advisory data timestamp, scanned targets, and result. Report stale feeds, unsupported ecosystems, skipped targets, and scan errors as coverage gaps. Require a complete, fresh scan for promotion or record an approved, expiring exception.
4. **Route findings to a queue someone owns.** Open one record per advisory and affected component, linking every affected release or environment. Record reachability, exposure, priority, the mitigation or fixed version, owner, deadline, and verification evidence. Block newly introduced findings and artifact promotions that exceed the project’s release policy. Track existing exposure against its deadline and escalate overdue findings.

## Triage, apply, and verify fixes

Confirm the affected version, configuration, and whether the vulnerable code can run in the environments you support. Check the reachability and exposure of the affected feature, the privileges it runs with, and the impact on users and data. Use CISA KEV and vendor reports for evidence of exploitation, FIRST EPSS for estimated likelihood of exploitation in the wild within 30 days, and CVSS for severity. Keep uncertain findings under investigation with an owner and a review deadline. If using a supplier’s Vulnerability Exploitability eXchange (VEX) statement, check that its scope and justification match the exact product and release. [CISA KEV catalog](https://www.cisa.gov/known-exploited-vulnerabilities-catalog) · [FIRST EPSS](https://www.first.org/epss/) · [FIRST CVSS](https://www.first.org/cvss/) · [CISA guidance on VEX](https://www.cisa.gov/sites/default/files/2023-11/When-to-Issue-a-VEX-508c.pdf)

The table gives example targets measured from detection or receipt of a credible report. Agree on targets your project can support and escalate promptly when you expect to miss one. [NIST patch management planning guide](https://csrc.nist.gov/pubs/sp/800/40/r4/final)

| Validated priority | Example response target |
| --- | --- |
| Known exploitation with a credible path to your users or systems | Start triage immediately, contain within 24 hours, and ship or deploy a verified fix within 72 hours when available. |
| Critical impact with a reachable path | Triage within one business day and fix within 7 days. |
| High impact with plausible exposure | Triage within three business days and fix within 14 days. |
| Other confirmed findings | Triage in the weekly review and target a fix within 30 days. |

1. **Contain if you need time.** Disable the affected feature, restrict access, or isolate the affected workload as appropriate. If a fix is unavailable or the deadline will slip, record the residual risk, mitigation, accountable approver, and expiry date. Recheck exceptions when exposure or advisory evidence changes, and reopen them at expiry unless resolved.
2. **Patch and release.** Update the dependency, toolchain, or base image and rebuild from clean inputs. Run relevant regression and compatibility checks, scan the rebuilt artifact, and roll it out. For distributed software, publish the fixed release and tell downstream users which versions to upgrade to and what mitigations are available.
3. **Verify and close.** Confirm the deployed digest or installed version in every affected environment, or verify the published artifact for a library or downloadable product. Rescan it and record the evidence. Track older affected releases that still need a fix or a support decision. Where exploitation is suspected, track incident response through its own closure criteria.

## Evolving security protocols

**Evolve the response process.** Keep scan scope, source selection, release gates, and exception criteria in version control. Track scan coverage, advisory data freshness, time to triage and verified remediation, and overdue exceptions. Use quarterly reviews and incident findings to change specific controls. For example, if a release scan missed a platform variant, add that variant to the release check and test that promotion catches missing results. Trial new rules on representative projects or builds, then set a date to enforce them. [NIST Secure Software Development Framework](https://csrc.nist.gov/pubs/sp/800/218/final)

**Evolve the software protocols.** For authentication, authorization, transport, and signed data formats, use maintained standards and libraries. Document the trust boundaries, supported versions, and guarantees that every version must preserve. Define the minimum security requirements for any negotiated version or capability. Protect negotiation using the standard’s mechanisms, and reject connections or operations that fall below those requirements. Exercise version and extension handling in normal interoperability tests. [IETF RFC 9170 on protocol extensibility](https://www.rfc-editor.org/rfc/rfc9170.html) · [IETF RFC 9413 on protocol maintenance](https://www.rfc-editor.org/rfc/rfc9413.html)

**Plan migration and retirement together.** Test the supported client and server combinations, including invalid and retired versions. Roll out the new behavior in stages, monitor adoption and errors, and keep rollback within the supported security baseline. Give any compatibility exception an owner and an expiry date. Publish the migration deadline, then remove retired paths and confirm they are disabled across the fleet or from supported releases. [IETF RFC 9413 on protocol maintenance](https://www.rfc-editor.org/rfc/rfc9413.html)

## Reporting a vulnerability in Ticket

Report suspected vulnerabilities privately using the project's disclosure process. [Ticket vulnerability disclosure policy](.github/SECURITY.md)
