---
name: crew-powerbi
description: Use when building or changing Power BI datasets, semantic models, DAX measures, reports or refresh schedules.
---

# Power BI engineering

1. Model as a star schema; keep transformations upstream where possible.
2. Name measures clearly and keep DAX readable; document each measure's
   definition on a Windshift page.
3. Apply row-level security according to the data classification.
4. Keep report files in source control (PBIP) and describe visual changes with
   screenshots in the item comments.
