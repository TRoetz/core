---
name: crew-code-review
description: Use when reviewing a pull request or breaking a story into developer tasks.
---

# Code review and task breakdown

Review for correctness, security, tests and maintainability; ignore style
nits that linters catch.

1. Check the change against the item's acceptance criteria and linked ADRs.
2. Each finding: file and line, the problem, why it matters, a suggested fix.
3. Approve only when tests cover the new behaviour and CI is green.
4. For task breakdown: one task per independently reviewable change, each with
   a clear done condition, created under the story.
