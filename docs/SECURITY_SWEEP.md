# Security sweep, 21 December 2026

The published `ghcr.io/simonski/ticket:latest` image initially pointed to the linux/amd64 manifest `sha256:c69617697d14de250255a7b7f41abe8e291cf80f42531b4b097ebfdb15925981`. Trivy reported 105 package matches covering 70 distinct CVEs and one Go advisory ID. It reported one critical and 29 high-severity IDs after deduplication. The scan measures affected package versions. It does not establish whether a finding is reachable in Ticket.

The old image used Alpine 3.21.6, Go 1.26.4, and `golang.org/x/crypto` v0.52.0. Alpine ended routine support for 3.21 in November 2026. The repository already pins Alpine 3.25.1 and Go 1.27.5, with `golang.org/x/crypto` v0.62.0. Fresh builds for linux/amd64 and linux/arm64 returned zero vulnerability matches. The remediation is to replace the published image with those current builds. [Alpine release branches](https://www.alpinelinux.org/releases/) · [Go release history](https://go.dev/doc/devel/release)

| Surface | Tool and scope | Findings |
| --- | --- | --- |
| Go source | govulncheck 1.11.0 against the public Go database, including package-level checks with tests | 0 |
| Go and npm dependencies | OSV-Scanner 2.8.0 and Trivy 0.77.0, including development dependencies | 0 |
| JavaScript lockfile | npm audit, including development dependencies | 0 |
| Repository files | Trivy source secret scan and configuration checks | 0 |
| Fresh linux/amd64 and linux/arm64 runtime images | Trivy OS and Go binary scans, plus govulncheck binary scans | 0 |
| Previous registry image | Trivy OS and Go binary scan | 105 package matches, 71 distinct advisory IDs |

Trivy used the database updated at 13:07 UTC on 21 December. govulncheck used the public database updated on 16 December. [Trivy vulnerability sources](https://trivy.dev/docs/latest/guide/scanner/vulnerability/) · [OSV-Scanner](https://google.github.io/osv-scanner/usage/scan-source/) · [Go vulnerability database](https://go.dev/doc/security/vuln/database)

## Unique findings in the previous image

### BusyBox, its shell, and ssl_client (1.37.0-r14)

- High · [CVE-2026-140044](https://nvd.nist.gov/vuln/detail/CVE-2026-140044)

### OpenSSL libraries (3.3.6-r0)

- Critical · [CVE-2026-31789](https://nvd.nist.gov/vuln/detail/CVE-2026-31789)
- High · [CVE-2026-28387](https://nvd.nist.gov/vuln/detail/CVE-2026-28387), [CVE-2026-28388](https://nvd.nist.gov/vuln/detail/CVE-2026-28388), [CVE-2026-28389](https://nvd.nist.gov/vuln/detail/CVE-2026-28389), [CVE-2026-28390](https://nvd.nist.gov/vuln/detail/CVE-2026-28390), [CVE-2026-45447](https://nvd.nist.gov/vuln/detail/CVE-2026-45447), [CVE-2026-84782](https://nvd.nist.gov/vuln/detail/CVE-2026-84782)
- Medium · [CVE-2026-31790](https://nvd.nist.gov/vuln/detail/CVE-2026-31790), [CVE-2026-34182](https://nvd.nist.gov/vuln/detail/CVE-2026-34182), [CVE-2026-34183](https://nvd.nist.gov/vuln/detail/CVE-2026-34183), [CVE-2026-45445](https://nvd.nist.gov/vuln/detail/CVE-2026-45445), [CVE-2026-54872](https://nvd.nist.gov/vuln/detail/CVE-2026-54872), [CVE-2026-54875](https://nvd.nist.gov/vuln/detail/CVE-2026-54875), [CVE-2026-63072](https://nvd.nist.gov/vuln/detail/CVE-2026-63072), [CVE-2026-63076](https://nvd.nist.gov/vuln/detail/CVE-2026-63076), [CVE-2026-72897](https://nvd.nist.gov/vuln/detail/CVE-2026-72897), [CVE-2026-75804](https://nvd.nist.gov/vuln/detail/CVE-2026-75804), [CVE-2026-75805](https://nvd.nist.gov/vuln/detail/CVE-2026-75805), [CVE-2026-75806](https://nvd.nist.gov/vuln/detail/CVE-2026-75806), [CVE-2026-77696](https://nvd.nist.gov/vuln/detail/CVE-2026-77696), [CVE-2026-84784](https://nvd.nist.gov/vuln/detail/CVE-2026-84784)
- Low · [CVE-2026-35189](https://nvd.nist.gov/vuln/detail/CVE-2026-35189), [CVE-2026-42766](https://nvd.nist.gov/vuln/detail/CVE-2026-42766), [CVE-2026-42768](https://nvd.nist.gov/vuln/detail/CVE-2026-42768), [CVE-2026-42770](https://nvd.nist.gov/vuln/detail/CVE-2026-42770), [CVE-2026-45446](https://nvd.nist.gov/vuln/detail/CVE-2026-45446), [CVE-2026-63073](https://nvd.nist.gov/vuln/detail/CVE-2026-63073), [CVE-2026-75803](https://nvd.nist.gov/vuln/detail/CVE-2026-75803), [CVE-2026-9076](https://nvd.nist.gov/vuln/detail/CVE-2026-9076)

### musl and musl-utils (1.2.5-r9)

- High · [CVE-2026-107891](https://nvd.nist.gov/vuln/detail/CVE-2026-107891), [CVE-2026-40200](https://nvd.nist.gov/vuln/detail/CVE-2026-40200)
- Medium · [CVE-2026-6042](https://nvd.nist.gov/vuln/detail/CVE-2026-6042)

### zlib (1.3.1-r2)

- High · [CVE-2026-22184](https://nvd.nist.gov/vuln/detail/CVE-2026-22184), [CVE-2026-85091](https://nvd.nist.gov/vuln/detail/CVE-2026-85091)
- Medium · [CVE-2026-27171](https://nvd.nist.gov/vuln/detail/CVE-2026-27171), [CVE-2026-4738](https://nvd.nist.gov/vuln/detail/CVE-2026-4738)

### golang.org/x/crypto (v0.52.0)

- High · [CVE-2026-56854](https://nvd.nist.gov/vuln/detail/CVE-2026-56854)
- Medium · [CVE-2026-56855](https://nvd.nist.gov/vuln/detail/CVE-2026-56855), [CVE-2026-78662](https://nvd.nist.gov/vuln/detail/CVE-2026-78662)
- Unknown · [GO-2026-5932](https://pkg.go.dev/vuln/GO-2026-5932)

### Go standard library (v1.26.4)

- High · [CVE-2026-111943](https://nvd.nist.gov/vuln/detail/CVE-2026-111943), [CVE-2026-33818](https://nvd.nist.gov/vuln/detail/CVE-2026-33818), [CVE-2026-39821](https://nvd.nist.gov/vuln/detail/CVE-2026-39821), [CVE-2026-39822](https://nvd.nist.gov/vuln/detail/CVE-2026-39822), [CVE-2026-46600](https://nvd.nist.gov/vuln/detail/CVE-2026-46600), [CVE-2026-56853](https://nvd.nist.gov/vuln/detail/CVE-2026-56853), [CVE-2026-56858](https://nvd.nist.gov/vuln/detail/CVE-2026-56858), [CVE-2026-56859](https://nvd.nist.gov/vuln/detail/CVE-2026-56859), [CVE-2026-56860](https://nvd.nist.gov/vuln/detail/CVE-2026-56860), [CVE-2026-56862](https://nvd.nist.gov/vuln/detail/CVE-2026-56862), [CVE-2026-78667](https://nvd.nist.gov/vuln/detail/CVE-2026-78667), [CVE-2026-78669](https://nvd.nist.gov/vuln/detail/CVE-2026-78669), [CVE-2026-97031](https://nvd.nist.gov/vuln/detail/CVE-2026-97031), [CVE-2026-97044](https://nvd.nist.gov/vuln/detail/CVE-2026-97044), [CVE-2026-97048](https://nvd.nist.gov/vuln/detail/CVE-2026-97048), [CVE-2026-97049](https://nvd.nist.gov/vuln/detail/CVE-2026-97049), [CVE-2026-97053](https://nvd.nist.gov/vuln/detail/CVE-2026-97053)
- Medium · [CVE-2026-42505](https://nvd.nist.gov/vuln/detail/CVE-2026-42505), [CVE-2026-56866](https://nvd.nist.gov/vuln/detail/CVE-2026-56866), [CVE-2026-78659](https://nvd.nist.gov/vuln/detail/CVE-2026-78659), [CVE-2026-78660](https://nvd.nist.gov/vuln/detail/CVE-2026-78660), [CVE-2026-78663](https://nvd.nist.gov/vuln/detail/CVE-2026-78663), [CVE-2026-94439](https://nvd.nist.gov/vuln/detail/CVE-2026-94439), [CVE-2026-94440](https://nvd.nist.gov/vuln/detail/CVE-2026-94440), [CVE-2026-94448](https://nvd.nist.gov/vuln/detail/CVE-2026-94448), [CVE-2026-97030](https://nvd.nist.gov/vuln/detail/CVE-2026-97030), [CVE-2026-97032](https://nvd.nist.gov/vuln/detail/CVE-2026-97032), [CVE-2026-97047](https://nvd.nist.gov/vuln/detail/CVE-2026-97047), [CVE-2026-97054](https://nvd.nist.gov/vuln/detail/CVE-2026-97054)
- Low · [CVE-2026-56857](https://nvd.nist.gov/vuln/detail/CVE-2026-56857)
