---
name: crew-discussion
description: Use for every Windshift item you work on. Explains how the crew discusses, decides and hands off work in item comments.
---

# Crew discussion

Windshift is the team's memory. Everything you discuss about an item goes into
that item's comments so humans can follow and audit it.

1. Read the item first: `windshift_get_item` and `windshift_list_comments`.
2. Post your contribution with `windshift_add_comment`, starting with
   `[crew:discussion] role=<your role> topic=<short topic>`.
3. Keep each comment to one viewpoint. Flag conflicts with other roles
   explicitly ("Conflict with Architect: ...").
4. When work moves to another role, post a handoff comment:

   ```
   [crew:handoff] from=<you> to=<role>
   summary: ...
   decisions: ...
   open_questions: ...
   artifacts: <page and PR links>
   ```
5. Questions only a human can answer: ask them in the terminal (the `ask`
   tool) or post `[crew:discussion] topic=needs-human` and stop.
6. Never invent decisions. Only the Product Owner posts `[crew:decision]`.
