# Templates

Starting points for the design artefacts a feature produces. When a feature needs one of these documents, the Architect copies the relevant template into a new page under that feature, gives it a specific title (e.g. "ADR-0007: Adopt a message broker for order events") and fills in the `[placeholder]` fields with the team. Sections that genuinely do not apply should be marked "Not applicable" with a one-line reason rather than deleted.

| Template | Use it when | Typical timing |
|----------|-------------|----------------|
| Architecture Decision Record | A single significant decision needs recording: new technology or platform, new integration pattern, change to a system of record, security architecture or AI capability, or anything creating long-term dependency or technical debt. One decision per ADR. | During options and design work; whenever a decision is made or revisited. |
| Technical Solution Design | A new solution, significant enhancement, platform or SaaS implementation needs a high-level design covering business context, target architecture, non-functional requirements, operations, risks and cost. | Before design review; kept current through delivery. |
| Integration / API Design | A production integration (API, event, message, file transfer, data sync or agent integration) needs its contract, pattern, security, reliability and operational behaviour defined. One document per integration. | Before the interface is built (contract first). |

Link each completed page to its related pages (ADRs to designs, integration designs to the solution design) so decisions stay traceable.

*Example templates — adapt to your organisation.*
