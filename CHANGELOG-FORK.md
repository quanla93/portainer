# Portainer fork changelog

This file tracks changes specific to the `quanla93/portainer` CE fork. Upstream Portainer release notes remain authoritative for changes not listed here.

## 2.45.6-ce-r2.1

### Changes

- Integrated the upstream Portainer `2.45.6` source tag. See the [official Portainer 2.45.6 release notes](https://github.com/portainer/portainer/releases/tag/2.45.6) for upstream changes.
- Environment roles are now enforced by the server. Users with the helpdesk or read-only role, or with an unknown role ID, can only read on the environments where they hold that role. Changes, container and pod consoles, and container exports are refused with HTTP 403 on the Docker, Kubernetes and Azure proxies, stacks, websockets and Helm.
- Environment administrator has the same access as standard user. Helpdesk is read-only on the resources assigned to the user. Portainer administrators are not affected.
- Changing the URL, credentials or polling interval of a git source now requires access to everything that uses it. Users who are not administrators must be the author of every stack and custom template that uses the source, with write access to the environments of those stacks. Renaming a source is not affected.
- Changing the URL of a git source, or turning off its TLS verification, now requires the password again when the source has one. The same applies to the connection test and to the git settings of stacks, for administrators too. Otherwise the request is refused with HTTP 400.
- A stack only shares an existing git source when the URL, credentials and TLS setting all match. Sources that differ only by the TLS setting are kept apart.
- Automatic updates, from polling or a webhook, are skipped for stacks whose author has a restricted role on the environment. The running stack is left as it is and the server logs a warning.
- The server logs a warning at startup when existing access policies use a restricted role.

### Fixes

- OAuth team mapping rules must match the whole claim value, and mapped teams are removed when the claim is missing or empty.
- Creating or updating a stack or custom template fails with HTTP 409 when its git source changes in the meantime. A source also counts as used while a stack is being created from it.
- The settings API no longer returns the S3 secret access key or the backup encryption password.
- Roles chosen on the environment access page are now saved, and the roles list and effective access views show the correct role names.

### Upgrade notes

- Users with role 2 (helpdesk), role 4 (read-only) or an unknown role ID lose write access. Review the access policies of environments and environment groups before upgrading.
- Policies saved from the environment access page were stored without a role. They keep the same access as standard user until you reassign them; open the page and choose a role for each user and team.
- OAuth mapping rules now match the whole value. Replace a partial rule such as `admins` with `.*admins`.
- Automatic updates stop for stacks whose author, the last user who changed the stack, has role 2, role 4 or an unknown role ID. To resume them, a user with write access must save or redeploy the stack. Removing the author's access to the environment entirely does not stop automatic updates; only a restricted role does.
- Scripts that change the URL or turn off TLS verification of a git source or stack must send the password in the same request.
- Users who share a git source with other users can no longer change it. Ask an administrator, or use a separate source.
- A missing or empty OAuth claim removes the user from mapped teams at the next login. Check that your provider sends the claim.
- Users must log in again after the upgrade.
- Upgrade Portainer agents to `2.45.5` or later.

## 2.45.3-ce-r2.3

### Fixes

- Restore fork-specific API customizations required by the CE build, including OAuth team mappings, local-password visibility, container webhooks, and internal-auth settings.

## 2.45.3-ce-r2.2

### Fixes

- Restore the backend backup models required by the Backup Health Center so the Go server build completes.

## 2.45.3-ce-r2.1

### Changes

- Integrated the upstream Portainer `2.45.3` source tag. See the [official Portainer 2.45.3 release notes](https://github.com/portainer/portainer/releases/tag/2.45.3) for upstream changes.
- Retained the fork's Backup Health Center changes, including bounded backup-attempt history, S3-compatible bucket connectivity testing, backup outcome tracking, and next scheduled backup reporting.

## 2.45.2-ce-r2.1

### Changes

- Integrated the upstream Portainer `2.45.2` source tag. See the [official Portainer 2.45.2 release notes](https://github.com/portainer/portainer/releases/tag/2.45.2) for upstream changes.
- Added persistent, bounded backup-attempt history and an S3-compatible bucket connection test for the Backup Health Center.
- Recorded manual and scheduled S3 backup outcomes, duration, trigger, and safe error summaries in the status API.
- Added the calculated next scheduled backup time in UTC with timezone availability; disabled or invalid schedules report no next-run time. Existing backup status fields remain available.

## 2.45.1-ce-r2.2

### Changes

- Enabled scheduled S3-compatible Portainer backups in Community Edition.
- Added support for Cloudflare R2, AWS S3, MinIO, Wasabi, Backblaze B2 S3 API, and other S3-compatible endpoints.
- Added Cloudflare R2 endpoint guidance, five-field cron scheduling, backup status reporting, and credential redaction from the settings API.

## Release-note convention

For a curated GitHub release body, add a section named `## <version>` before pushing the matching `v<version>` tag (for example, `## 2.45.1-ce-r2.2`). If it is absent or empty, release automation generates notes from commits since the preceding version tag so image builds and release publication can still complete.

## 2.45.1 upstream integration

### Known issues

- None known at release time.

### Changes

- Integrated the Portainer `2.45.1` upstream snapshot (`bcfb8d279`), including security and dependency updates, FIPS checks, Helm and GitOps fixes, registry cache fixes, and Kubernetes/UI improvements.
- Carried forward the fork's CE customizations for OAuth/local accounts, RBAC role management, and stack/container webhooks.
- Built release images from this tag's complete source snapshot; this version includes all changes committed before the release tag, not only the commit that introduced the tag.

## 2.44.2-ce-unlocked

- Fixed local-user authentication visibility by exposing `UserHasPassword` in user listings and preventing it from being hidden in user inspect responses.

## 2.44.1-ce-unlocked

- Added local accounts with password authentication while OAuth or LDAP authentication is configured.
- Updated account UI to show the correct authentication method and password-change controls for local accounts.

## 2.44.0-ce-unlocked

- Enabled selected business OAuth functionality in the CE fork.
- Enabled stack and container webhooks and RBAC role management in CE, including role access-table UI and access-service mapping.
- Added fork release and Docker image automation for version tags.
