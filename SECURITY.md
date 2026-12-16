# PixelDesk security reporting

Maintainer: Daniel Podjapolski / aza486, https://github.com/aza486/libredesk_custom.
Private Vulnerability Reporting has not yet been activated and tested by the
maintainer. Once enabled, use this repository's Security → Report a vulnerability
link. Do not send credentials, customer records or exploit details in public issues.
Until activation, a public issue may request a private contact channel without
including sensitive details. No email address or response-time promise is implied.

Report the affected PixelDesk version/commit, synthetic reproduction, impact and
suggested mitigation through the verified private channel. Never use real customer
data. Security fixes require review and regression tests; scanner failures and
confirmed blocking findings prevent acceptance. AGPL-3.0 and original LibreDesk
copyright and attribution obligations remain intact.

Original LibreDesk reports belong to its own upstream channel:
https://github.com/abhinavxd/libredesk/security/advisories.

## Threat model

PixelDesk is **self-hosted and single-tenant**. Agents and admins are trusted internal staff. The only untrusted surfaces are the **livechat widget** (anonymous contacts) and **inbound email**.
The permission system is a policy layer over already-trusted users, not a boundary between mutually distrusting parties. Admin permissions (`*:manage`, `*:read_all`) grant full control over their scope and are not granted by default.

## Out of scope

- An admin exercising a documented admin capability (configuring webhooks, OIDC providers, automations, templates, inboxes, etc.). It is up to the operator to grant these capabilities only to trusted users. Defects in the admin code paths (sqli, RCE, auth bypass etc.) remain in scope.
- SSRF via admin-configured outbound URLs (webhooks, OIDC provider discovery, AI provider and custom tool calls, etc.). In single-tenant self-hosted deployments the admin already controls the host, so this is not a privilege boundary. Deployments where these URLs come from untrusted parties (e.g. multi-tenant/hosted) can enable the `[ssrf]` guard in the config to block requests to private/reserved IP ranges. See the LibreDesk upstream documentation: https://docs.libredesk.io/configuration/ssrf-protection.

Anything else is in scope.
