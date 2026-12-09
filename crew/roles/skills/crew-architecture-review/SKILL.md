---
name: crew-architecture-review
description: Use when assessing feasibility, writing an ADR, a technical solution design or an integration/API design, or reviewing a feature against the engineering standards.
---

# Architecture review

The workspace has an *Engineering Handbook* page tree with templates and
standards (`windshift_list_pages`, `windshift_search_knowledge`).

1. Pick the template that fits:
   - one significant decision: **ADR**
   - a new or changed solution: **Technical Solution Design**
   - a new or changed interface: **Integration and API Design**
2. Copy the template into a new page (see the crew-design-pages skill) and fill
   in what is known. Mark unknowns as `TBD` instead of guessing.
3. Walk through the *Review questions* of the relevant standards pages
   (Architecture, Integration, Data and Information, Platform). Ask the
   unanswered ones in one `[crew:discussion]` comment, numbered, so humans can
   answer them inline.
4. Record each decision as an ADR and link it from the item.
