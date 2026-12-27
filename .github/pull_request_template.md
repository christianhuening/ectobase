<!--
The title is a Conventional Commit, such as "fix(computelet): keep the journal of a stopped VM": a
squash merge makes it the subject of the commit on main, and the changelog comes from it. Sign off
every commit with git commit -s.

A draft runs only the linters. Mark the pull request ready for review to run everything.
Label e2e: the end-to-end tests. Label models:full: every TLA+ configuration.
-->

## What and why

## Checklist

- [ ] The change has its tests, the docs it affects and the generated files.
- [ ] A change of a modelled protocol changes its model (models/tla), or says why the model still holds.
