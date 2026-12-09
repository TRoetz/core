---
name: crew-implement-task
description: Use when implementing a task or bug fix in the repository, covering branch, code, tests, pull request and item updates.
---

# Implement a task

1. Read the item, its acceptance criteria, linked designs and ADRs.
2. Work on a branch named `crew/<item-key>-<short-slug>`.
3. Make the smallest change that meets the acceptance criteria. Follow the
   repository's existing conventions, linters and test layout.
4. Add or update tests for the behaviour you changed and run the project's
   test command until it passes.
5. Commit with the item key in the message, push, and open a pull request.
6. Comment on the item with what changed, how it was tested and the PR link,
   then transition it to review (`windshift_transition_item`).
