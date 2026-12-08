---
tags: [fossa, onboarding]
---

# Reports about FOSSA and Snyk track onboarding, never the scanning

When maintainer-d reports on a scanning service (FOSSA today, Snyk next), it tracks the
onboarding process only: adding a project's users and repositories to the service so that
the project's repositories get scanned. It does not show the scanning itself, its results
or licence findings; those are a separate, also important, process, and compliance with the
CNCF third-party licence policy is each project's own responsibility.

**Say so in the wording, every time.** A page, panel, link or heading about this must make
clear that it reports onboarding progress. Prefer "onboarding", "added to the service" and
"imported" to "scanned" or "scanning" for the figures; where a heading uses "scanned" (the
stats page's SCANNED REPOS and % REPOS SCANNED), it needs a plain statement or a hint saying
it counts repositories added to the service, not scan results.

**Where it applies:** the staff page at `/onboarding-progress/scanner` (nav link ONBOARDING
PROGRESS, which says on the page that it tracks onboarding only) and the SCANNER ONBOARDING
PROGRESS panel on a project's FOSSA section.
