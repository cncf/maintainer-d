---
tags: [dot-project, maintainers, migration]
---

# Legacy roll call is for .project holdouts, sourced from the foundation CSV

Projects that have not adopted a `.project` repo (the "holdouts") are the only
projects still using the legacy maintainer roll call section on the project
page. Their registered maintainers come from the CNCF foundation file
`project-maintainers.csv` in `github.com/cncf/foundation` (on the `main` branch).

**Decision (deferred):** use that CSV as the source of registered maintainers
for holdout projects, and hide the legacy roll call for every project that
uses `.project`. This is planned but not yet built. Until it lands, the legacy
roll call section stays on the project page for all projects, and new projects
are no longer added with a legacy maintainer file (the new project page only
accepts a `.project` maintainers.yaml).

**Alternatives:** none were weighed; the CSV is the one list of holdouts and their
maintainers that the foundation already maintains.
