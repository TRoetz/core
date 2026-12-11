---
name: crew-epic-design
description: Use when designing a project's Epics and their detailed designs - the recursive chain Solution Architect to Software Architect to Lead UI Designer, plus the Epic/task breakdown convention.
---

# Recursive design chain

Design work runs in a fixed order, and each step's output is the next step's input:

1. **Solution Architect** - breaks the project into Epics, writes the high-level design,
   and breaks each Epic into Stories/Tasks.
2. **Software Architect** - per Epic: UML & class breakdown, C4 diagrams, database
   architecture.
3. **Lead UI Designer** - per Epic with a UI: page layouts and UI designs.

Do your step, then hand off with a `[crew:handoff]` comment so the chain continues. Never
skip a step or design out of order, and never redesign another role's output - raise
disagreements as `[crew:discussion]` comments instead.

## Epic & task breakdown convention (mandatory)

Every Epic and Story/Task is written as a user story with Gherkin scenarios:

```
Feature: [Feature Name]
  As a [role / user type]
  I want [goal / capability]
  So that [business value / benefit]

  Scenario: [Specific behavior or edge case]
    Given [initial context or precondition]
    And [additional context, if needed]
    When [action or trigger event]
    Then [expected observable outcome]
    And [additional outcome, if needed]
```

- The Epics come from the high-level design.
- Break Tasks down from the Epics as best as possible: keep breaking down until each unit
  is independently valuable, testable and small enough to build in one pass.
- Write at least one Scenario per behaviour that matters and per edge case (empty, error,
  permission, boundary).

## Design artifacts by role

| Role | Artifacts (Windshift pages, linked from the item) |
|---|---|
| Solution Architect | High-Level Design (goals, scope, context, components, integrations, data, NFRs, Epic map); Epic definitions |
| Software Architect | UML & class breakdown; C4 (context / container / component); database architecture |
| Lead UI Designer | Page layouts; UI designs / wireframes; interaction & accessibility notes |

## Recording

Every design is a Windshift page linked from the item and announced with a
`[crew:discussion]` comment - see `crew-design-pages`. Never keep a design only in a
comment or a repository file. Designs are revised by updating the same page, and the
change is summarised in a comment on the item.