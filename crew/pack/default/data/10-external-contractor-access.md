# External Contractor Access to Collaboration Sites

This procedure describes how to give named external contractors, vendors and consultants controlled access to documents on the organisation's collaboration platform (e.g. Microsoft SharePoint/Teams, Google Workspace shared drives, Box, Confluence) using guest identities in the identity provider (e.g. Microsoft Entra B2B, Okta, Google Cloud Identity). It applies the *External Collaboration and Guest Access* standard.

It covers **controlled collaboration with identifiable parties**. Publication to, or submissions from, the general public need a different pattern with different identity, privacy, records and lifecycle controls.

## Approach

Do **not** share via anonymous or "anyone with the link" links. Instead use:

- Individual guest accounts in the identity provider
- Dedicated collaboration sites with standard owner/member/visitor groups
- Read-only (visitor) permissions by default
- Conditional access with MFA
- Access reviews and expiry-based access
- Lifecycle management and controlled offboarding

This gives individual accountability, full auditability, MFA enforcement, easy offboarding and least privilege, in line with Zero Trust.

### Choosing the access mechanism

| Scenario | Mechanism |
|----------|-----------|
| Ongoing named collaboration | Guest (B2B) identity added to a site or workspace |
| One-off sharing with a named recipient | Specific-people sharing authenticated by guest identity or one-time passcode |
| Cross-organisation channels | Platform's approved cross-tenant/shared-channel feature |
| Chat and calls only | Federation |
| Public content | Approved public-facing service, or a formally authorised, bounded public-link exception |

Anonymous links are prohibited for collaboration, working, personal, confidential and restricted information.

## Option 1 (preferred): dedicated vendor collaboration site

Suits long-running projects, major programmes, strategic suppliers, managed service providers and multi-vendor initiatives. Benefits: simple permissions, easy audit and access reviews, clean offboarding, lower risk.

```text
Vendor Collaboration – <Vendor name>
├── Contracts
├── Deliverables
├── Design documents
├── Reports
└── Shared documents
```

For several vendors on one programme, a shared external collaboration site can hold one area per vendor plus a shared deliverables area – keep names simple and grant each vendor only its own area.

### Permission model

| Group | Permission |
|-------|------------|
| Internal owners | Full control |
| Internal members | Contribute |
| Vendor guests (via vendor security group) | Read only (visitors) |

Grant Edit only where a documented need exists; Read is the default.

### Setup steps

1. **Create the site** – private team site named `Vendor Collaboration – <Vendor>`; external sharing limited to new and existing guests (not anyone); apply the sensitivity label matching the content's classification; assign an internal owner.
2. **Confirm site groups** – owners (full control), members (contribute), visitors (read).
3. **Create a vendor security group** in the identity provider, with assigned membership, using a naming convention such as `SG-<PLATFORM>-VENDOR-<NAME>-READ`.
4. **Add the vendor group to the site's visitors group** so all vendor users inherit read-only access. Do not assign permissions to individuals directly.
5. **Invite guests** (see *Guest configuration*) and add them to the vendor group.
6. **Validate**: contractors can open the site, view, search and download; they cannot edit, delete, share, create content or manage permissions.

## Option 2: read-only access to a specific folder

Only for short, low-complexity engagements needing a small subset of documents where a dedicated site is not justified. Quick to set up but harder to manage: broken inheritance adds complexity and audit effort, and permissions drift. Prefer site-level security and fewer unique permissions where practical.

1. Create a dedicated folder or library (e.g. `Shared documents/Vendor read only`).
2. Stop permission inheritance on that folder only.
3. Remove inherited groups that are not needed.
4. Grant the vendor security group **Read**. Share folders, not individual files; no direct user permissions.
5. Validate: vendor can view and download folder contents; cannot see parent or restricted areas, edit, delete, share or change permissions.

## Guest configuration

1. **Tenant external collaboration settings** – guest invitations enabled only for authorised inviters; guest permissions and directory visibility restricted; guests cannot be assigned admin roles; restrict allowed partner domains if practical.
2. **Invite the guest** with display name, work email, company and internal sponsor. One account per person – shared vendor mailboxes (e.g. `projects@vendor.example`) are prohibited.
3. **Guest accepts**: accepts invitation, authenticates, registers MFA.
4. **Add the guest to the vendor security group.**
5. **Confirm**: site access, group membership, MFA registration, conditional access compliance.

## Conditional access

**Baseline policy (e.g. `CA-EXT-001-ExternalUsers-MFA`)**

| Setting | Value |
|---------|-------|
| Users | All guest and external users; exclude emergency (break-glass) accounts |
| Applications | Collaboration platform, document sites, file storage, office web apps |
| Conditions | Any location and client type (browser, mobile, desktop) |
| Grant | Require MFA |
| Session | Sign-in frequency ~12 hours; no persistent browser session; session restrictions (e.g. block download on unmanaged devices) where supported |

**Enhanced policy for sensitive content (e.g. `CA-EXT-002-ExternalUsers-HighRisk`)**: block high-risk sign-ins and users; optionally require compliant device or app protection and terms-of-use acceptance.

## Access review

**Policy (e.g. `AR-EXT-001-VendorAccessReview`)**: quarterly by default (monthly for sensitive environments; never less often than six-monthly), scoped to vendor security groups, site visitor groups and all guest users.

- **Reviewers:** sponsor, project manager or site owner; information owner as secondary.
- **Reviewer confirms:** engagement still active, user still needs access, permission level appropriate, sponsor valid, contract not expired.
- **No response:** remove access automatically.
- **Overdue review:** escalate to project manager, sponsor and identity administration.

## Validation checklists

**Option 1 – dedicated site**

- [ ] Site created, correctly classified/labelled, owner assigned, external sharing limited to guests
- [ ] Owners, members and visitors groups configured; vendor group in visitors
- [ ] Individual guest accounts only; invitations accepted
- [ ] MFA enforced, conditional access applied, sponsor assigned, access review configured, expiry set
- [ ] Contractor can open, view and download; cannot edit, delete or share
- [ ] Audit logs generated

**Option 2 – shared folder**

- [ ] Folder created, inheritance broken, permissions reviewed
- [ ] Vendor group has Read; no direct user permissions
- [ ] Guest onboarded with MFA, conditional access and access review
- [ ] Vendor can view and download; cannot reach parent content, edit, delete or change permissions

## Offboarding

- [ ] Sponsor confirms engagement closure
- [ ] Remove user from site and vendor security groups
- [ ] Disable, then delete, the guest account
- [ ] Retain audit logs per retention policy
- [ ] Close the access review and record offboarding evidence
- [ ] Archive or retain site content per records obligations; project knowledge stays with the organisation

## Target state

```text
Vendor user → Guest identity → MFA + conditional access → Vendor security group
  → Site visitors group (read only) → Periodic access review → Automatic offboarding
```

Use Option 1 for all long-term engagements; reserve Option 2 for short, low-complexity ones.

## Review questions

1. Is Option 1 (dedicated site) or Option 2 (folder) proposed, and is the choice justified by engagement length and complexity?
2. Is access granted through a vendor security group into the visitors group, with no direct per-user permissions?
3. Does every contractor have an individual guest account with sponsor, expiry date and MFA – and no shared vendor mailboxes?
4. Is the site's external sharing setting limited to authenticated guests, with anonymous links disabled?
5. Does any contractor need more than Read, and if so, where is that need documented and approved?
6. Does the sensitivity label on the site match the highest classification of its content, and does it trigger the right controls?
7. Which conditional access policies apply to the guests, and is an enhanced policy needed for sensitive content?
8. What access review cadence is configured, who are the reviewers, and is access removed automatically when reviews go unanswered?
9. Has access been validated against the checklist, including negative tests (cannot edit, delete, share or reach parent content)?
10. What is the offboarding trigger and process, and how is deliverable content retained after the engagement ends?
