---
tags: [dot-project, maintainers, migration]
---

# Legacy roll call is for .project holdouts, listed in the foundation CSV

Projects that have not adopted a `.project` repo (the "holdouts") are the only
projects that keep the legacy roll call section on the project page. The
foundation lists them in `project-maintainers.csv` in `github.com/cncf/foundation`
(on the `main` branch).

**Built:** the project page shows the legacy roll call only for projects in that
CSV. The API reads the file at runtime, reuses it for six hours, and fails open
(every project keeps the section) when it cannot be read and nothing is cached.
A CSV row with a maturity starts a project; a row with a blank maturity is a
further team of the project above it (so "Kubernetes steering" matches the
project Kubernetes and Linkerd's second steering team is part of Linkerd). Every
other project has no LEGACY ROLL CALL entry, and its old `/github` address goes to
the DOT-PROJECT ROLL CALL section. New projects are added with a `.project`
maintainers.yaml only, never a legacy maintainer file.

**Deferred:** using the CSV's maintainers as the registered maintainers of the
holdout projects. Today holdouts still use their legacy maintainer file.

**Alternatives:** a fixed list of holdout names in the code was rejected, because it
drifts from the CSV as projects move to `.project`.
