---
name: crew-dbt-ssis
description: Use when building or changing data integration with dbt models and tests or SSIS packages and their deployment.
---

# Data integration (dbt and SSIS)

1. dbt: one model per grain, sources declared, `unique`/`not_null` tests on
   keys, documentation blocks for business logic; run `dbt build` before a PR.
2. SSIS: parameterise connections per environment, log row counts and errors,
   make packages re-runnable.
3. Describe the data flow (source, transformation, target, schedule) on a
   Windshift page and link it from the item.
