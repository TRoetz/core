# Information Governance

Information governance sets the policies, controls, ownership, lifecycle requirements and processes for managing **all** information as an organisational asset – whatever its format, location or platform. Data governance focuses mainly on structured and semi-structured business data; information governance also covers documents, email, contracts, records, images and video, chat and meeting content, collaboration sites, knowledge bases, reports, source code, architecture artefacts, AI knowledge repositories, prompts and AI-generated content.

The goal is information that is discoverable, protected, consistently classified, appropriately retained, compliant, traceable and reusable throughout its lifecycle.

## Principles

- **Information is an enterprise asset** with value beyond the system that created it.
- **Governance follows information** – obligations stay attached when information is copied, transformed, indexed or referenced. A Confidential document is Confidential in the document library, chat, data platform, BI report, search index and AI assistant alike.
- **Metadata first** – what cannot be identified, classified, owned or searched cannot be governed. Every asset needs an owner, classification, retention policy, business context and review status.
- **Govern once, consume many** – apply governance close to the source and propagate it, rather than inventing a model per platform.
- **AI requires governance** – training data, RAG repositories, search and vector indexes, prompts, outputs and assistant interactions are all in scope. AI governance is an extension of information governance.

## Framework components

Ownership · classification · metadata management · retention and disposal · records management · data protection · information sharing · knowledge management · AI governance · audit and compliance.

## Governance platform

An information governance / compliance platform (e.g. Microsoft Purview, Google Workspace data governance with DLP, or a records management suite such as OpenText) provides discovery, classification, cataloguing, metadata, lineage, sensitivity and retention labels, information protection and compliance controls. It spans the productivity suite and collaboration platform, the data platform and BI, and enterprise search and AI. It enables visibility and enforcement; it does not replace ownership.

## Classification and sensitivity labels

One taxonomy applies across all repositories – productivity suite, collaboration sites, email, file storage, wikis, data platform, BI, data products, knowledge bases and AI platforms.

| Level | Examples | Handling |
|-------|----------|----------|
| Open | Published reports, public policies, website content, open data, consultation material | Freely distributable |
| Internal | Procedures, working documents, meeting notes, operating guides | Authorised internal users; limited external sharing |
| Sensitive | Procurement and commercial material, internal planning, unpublished project documents, vendor evaluations | Need-to-know; controlled distribution |
| Confidential | Employee and payroll data, financial forecasts, negotiations, investigation files | Strong access limits, encryption, strict sharing controls |
| Restricted | Privileged access data, security investigations, critical infrastructure, legal privilege, incident response, highly sensitive personal information | Restricted distribution, enhanced monitoring, extra approvals |

**Sensitivity labels** (e.g. `Open`, `Internal`, `Sensitive`, `Confidential`, `Restricted` prefixed with the organisation's name) technically enforce the classification: encryption, watermarking, external sharing restrictions, access, device and download controls, and data loss prevention.

## Retention labels and records

Retention aligns with applicable privacy and records legislation, legal requirements, business need and information management policy. Example categories: general business, financial, procurement, personnel, contract, regulatory, infrastructure, architecture artefacts, project documentation, AI governance artefacts. Each category defines a retention period, disposal trigger and review requirement, applied through retention labels where possible.

Records must be identifiable, retainable, discoverable, protected and auditable on any platform, and obligations persist across platform changes.

## Collaboration platform governance

Collaboration sites and team workspaces (e.g. Microsoft Teams/SharePoint, Google Workspace shared drives, Confluence) are information repositories, not just communication tools. Governance should define site/team and channel ownership, classification, retention, metadata, lifecycle and external sharing controls.

| Role | Responsibility |
|------|----------------|
| Business owner | Accountable for the information |
| Site owner | Manages the collaboration space and membership |
| Information owner | Governs content |
| Data steward | Quality and classification |

Key expectations (detailed further in *External Collaboration and Guest Access*):

- External collaboration with vendors, consultants, partners and agencies is normal and should happen in organisation-managed workspaces, not by email attachment, removable media or personal cloud storage.
- Each major project or vendor engagement gets a dedicated workspace that is the authoritative home for designs, requirements, decisions, contracts and deliverables.
- External sharing is decided by classification, not platform. Open/Internal may be shared when justified; Sensitive only with approved parties; Confidential with owner approval; Restricted generally prohibited.
- Guests use identifiable accounts via the identity provider's guest/B2B capability, have sponsors, are reviewed and are removed when engagements end. Anonymous links are disabled unless explicitly approved.
- Project knowledge (solution designs, HLDs/LLDs, ADRs, runbooks, support guides) stays in organisation-controlled repositories after delivery ends.
- Every workspace has an owner, classification, retention policy, review date and lifecycle status (e.g. temporary project site, service knowledge base, official records repository).
- Membership, guest access, classification and retention are reviewed **quarterly for external sites** and **annually for internal-only sites**.

## Knowledge bases and source code

- **Knowledge bases** (intranet libraries, wikis, support portals, documentation sites) need ownership, classification, review dates and lifecycle management – stale knowledge is an organisational risk – and should be integrated with enterprise search.
- **Source code repositories** (e.g. GitHub, GitLab, Azure DevOps), infrastructure-as-code and documentation repositories need ownership, classification, retention and audit history.

## AI-specific requirements

- **Knowledge sources** for AI (collaboration sites, chat, wikis, data platform, BI, file shares) are governed to the same or higher standard, each with owner, classification, retention, review date and lineage. Documents used for grounding should carry owner, classification, review date, business area and system reference.
- **AI-generated content is information** – reports, summaries, emails, documentation, code and knowledge articles are governed like any other content. Classification follows the **subject matter, context and intended use**, never the fact that AI produced it: an AI-generated report containing restricted infrastructure detail is Restricted.
- **Prompts and responses** (system, operational and user prompts, responses, agent actions) need defined retention considering privacy, security, audit, legal and investigation needs.
- **AI knowledge lifecycle** – ingestion, classification, metadata tagging, indexing, embedding, retrieval, review and retirement are all governed. Embeddings and indexes inherit the obligations of their source.

## Audit

Audits validate ownership assignments, classification and retention compliance, access approvals, sharing controls, metadata quality, governance platform adoption and AI governance.

## Review questions

1. What unstructured information (documents, chat, email, recordings, knowledge articles, code) will the solution create or store, and where?
2. Does every repository or workspace involved have a business owner, site owner, classification, retention policy and review date?
3. How are sensitivity labels applied and enforced (encryption, DLP, sharing and download restrictions) in this solution?
4. Which retention categories apply, and what are the disposal triggers? Are any records subject to formal records obligations?
5. Will external parties collaborate on solution artefacts? Is that in an organisation-managed workspace with guest access appropriate to the classification?
6. How will project knowledge (designs, ADRs, runbooks) be kept in organisation-controlled repositories after delivery and vendor exit?
7. Which content sources feed AI search or assistants, and do they carry owner, classification, review date and lineage metadata?
8. How is AI-generated content classified and retained, and who is accountable for it?
9. What retention and access rules apply to prompts, responses and agent action logs?
10. How do embeddings and indexes inherit classification and get refreshed or purged when source content changes or is deleted?
11. How are source code and infrastructure-as-code repositories owned, classified and audited?
