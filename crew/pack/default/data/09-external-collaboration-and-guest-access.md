# External Collaboration and Guest Access

This standard sets the architecture, security, governance and lifecycle requirements for giving external parties – vendors, consultants, contractors, partner agencies and customers – access to the organisation's information, applications and collaboration environments.

It aims to enable legitimate collaboration while keeping external access authorised, least-privilege, time-bound and auditable, consistent with Zero Trust principles, information security management standards (e.g. ISO/IEC 27001 access control) and applicable privacy and records legislation.

**Scope:** guest identities in the identity provider; collaboration workspaces, document sites and personal file storage; productivity suite groups; low-code platforms; SaaS applications federated with the identity provider; externally accessible business applications; vendor, consultant, temporary project, partner and customer collaboration.

## Principles

| Principle | Meaning |
|-----------|---------|
| External collaboration is permitted | It is an approved capability where there is a legitimate need; controls enable rather than prohibit it. |
| Authorise before provisioning | Approval precedes provisioning. Being able to create an account is not authority to approve access. |
| Business ownership | Every external access has a business owner, information owner, resource owner and internal sponsor. |
| Least privilege | Minimum permissions, minimum scope, minimum duration, approved resources only. |
| Time-bound | External access is temporary by default; permanent access needs documented approval and periodic review. |
| Auditable | Every access decision is traceable, reviewable and reproducible. |

## Roles

| Role | Responsibilities |
|------|------------------|
| Business owner | Approves justification, accepts business risk, confirms ongoing need |
| Information owner | Classification, disclosure approval, review of sensitive access |
| Resource owner | Owns the workspace/site/application; validates permissions |
| Internal sponsor | Manages the relationship, justifies ongoing access, takes part in reviews, requests removal at engagement end |
| Identity / platform administration | Provisioning, deprovisioning, technical controls |
| Security | Standards, monitoring, incident response, assurance |
| Architecture | Approved patterns, exceptions, oversight |

## Approved patterns

| Pattern | Use for | Key requirements |
|---------|---------|------------------|
| Guest (B2B) identity in the identity provider (e.g. Microsoft Entra B2B, Okta, Google Cloud Identity) | Vendors, consultants, contractors, project participants, partner agencies | Named identity, MFA, conditional access, sponsor, expiry date |
| Collaboration workspace (team/channel) | Ongoing project collaboration | Owner, documented purpose, approved guest membership, classification |
| Document collaboration site | Sharing documents with named externals | Site owner, information owner, guest approval and access review processes |
| Approved business application | External users consuming business functions via a portal | Architecture approval |
| Customer portal / public identity | Large public audiences where individual guest provisioning is impractical | Architecture approval |

## Prohibited patterns

- **Identities:** unapproved invitations, self-service consumer guest accounts, shared or generic guest accounts, untracked guests.
- **Sharing:** anonymous or "anyone with the link" sharing, unmanaged external sharing, personal file storage used for business collaboration, permanent external links.
- **Governance:** guests without sponsor, expiry date, business purpose or owner; unapproved exceptions.

## Guest access request

| Section | Required content |
|---------|------------------|
| Identity | Full name, organisation, email |
| Business | Justification, project/service reference, contract reference |
| Ownership | Sponsor, business owner, information owner, resource owner |
| Access | Requested resources, permission level, start and expiry dates |
| Security | Classification, special conditions, risk assessment reference where required |

## Guest lifecycle

1. **Request** – mandatory information recorded before review.
2. **Approval** – business, information and resource owners; security, privacy or architecture review if needed.
3. **Provisioning** – named account, approvals recorded, MFA and conditional access applied, expiry and ownership set.
4. **Onboarding** – invitation accepted, authentication registered, onboarding validated.
5. **Active use** – sign-ins, audit logs and security events monitored; changes authorised.
6. **Access review** – every **six months** for standard collaboration, **quarterly** for sensitive information: still needed, permissions appropriate, sponsor and resource owner still valid.
7. **Renewal** – re-validate need, refresh approvals, set a new expiry.
8. **Removal** – at project/contract end, expiry, failed review, sponsor departure, unacceptable risk or end of need.
9. **Deletion** – after removal, subject to retention, once no approved access remains.

**Inactivity:** detect inactive guests, notify sponsors, review and remove automatically where appropriate.

**Access reviews** cover workspace memberships, site permissions, groups, direct file permissions, application assignments and the guest accounts themselves – not group membership alone. A directory-level guest review capability must exist.

## Security requirements

- **Authentication:** MFA and conditional access are mandatory.
- **Identity assurance:** named identities only, no shared credentials, unique accountability.
- **Authorisation:** least privilege, approved resources, time-bound.
- **Monitoring:** audit logging, sign-in monitoring, security alerts, review evidence.

## Classification-based sharing

| Classification | External sharing |
|----------------|------------------|
| Open | Permitted |
| Internal | Business approval required |
| Sensitive | Business approval plus additional controls |
| Confidential / Restricted | Information owner approval, security review, additional controls, documented risk acceptance where required |

## Exceptions, registers and reporting

Exceptions document justification, risk assessment, compensating controls, approver, review and expiry dates; they are time-bound, periodically reviewed and recorded in a central exception register.

- **Guest register:** guest ID, name, organisation, email, sponsor, business/information/resource owners, approval date, expiry date, last review, last sign-in, status.
- **Exception register:** ID, description, control waived, risk rating, compensating controls, business owner, approver, approval/expiry/review dates, status.
- **Quarterly metrics:** total, new, expired, inactive and removed guests; guests without sponsors; reviews pending, completed and failed; anonymous links detected; external sharing incidents; active and expired exceptions.

Non-compliance may lead to access removal, service restrictions, security or architecture review, or formal risk acceptance.

**Architecture approval is required** for anonymous sharing, consumer identities, new external collaboration patterns, alternative identity providers, bypassing the guest (B2B) mechanism, or any exception to this standard.

## Definition of done

No external identity exists in an organisation-managed environment unless it has a documented business purpose, accountable owner, approval, applied security controls, expiry date, review schedule, removal process and audit evidence.

## Review questions

1. Which external parties need access, to which resources, and what is the documented business justification?
2. Which approved pattern is used (guest identity, collaboration workspace, document site, business application, customer portal), and does any deviation need architecture approval?
3. Does every external user have a named identity, MFA, conditional access, an internal sponsor and an expiry date?
4. Are anonymous links, "anyone" links, shared or generic accounts and personal file storage excluded by configuration, not just policy?
5. What is the highest classification external users can reach, and have the information owner and security approved it?
6. How are access reviews scheduled (six-monthly or quarterly), who reviews, and what happens if a review is not completed?
7. How is inactivity detected and acted on?
8. What triggers removal (contract end, sponsor departure, expiry), and is offboarding automated and evidenced?
9. Are guest and exception registers updated as part of delivery?
10. Does the solution introduce public or consumer identities, an alternative identity provider, or any exception requiring formal approval?
11. What audit logs and sign-in monitoring are in place for external users, and how long are they retained?
