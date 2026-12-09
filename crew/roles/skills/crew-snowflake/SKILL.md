---
name: crew-snowflake
description: Use when designing or changing Snowflake schemas, warehouses, roles, tasks, streams or SQL transformations.
---

# Snowflake engineering

1. Follow the existing database, schema and naming conventions; keep DDL in
   version-controlled, idempotent migration scripts.
2. Grant through roles (least privilege); never grant to users directly.
3. Size warehouses for the workload and set auto-suspend.
4. Prefer incremental loads (streams/tasks or merge) over full reloads.
5. Document data contracts and lineage on a Windshift page linked to the item.
