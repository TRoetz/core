---
name: crew-backlog-refinement
description: Use when shaping, splitting, prioritising or writing acceptance criteria for initiatives, epics, features and stories.
---

# Backlog refinement

1. State the user value in one sentence: "As a <who> I want <what> so that <why>".
2. Write acceptance criteria as a checklist of observable outcomes
   (Given/When/Then when behaviour is subtle).
3. Split work so each child is independently valuable and testable; prefer
   vertical slices over technical layers.
4. Create children one hierarchy level below the parent (Initiative > Epic >
   Story/Task) with `windshift_create_item` and the parent's id.
5. Record priority and the reasoning in a `[crew:decision]` comment.
