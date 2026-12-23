# CDD: Locations and Venue Selection

**Status:** ready-for-agent  
**Date:** 2026-11-27  
**Related:** [HTTP API Architecture](../adr/0012-api-architecture.md); [Group Membership and Configuration](../adr/0011-group-membership.md); [OpenAPI](../pubnightpicker-openapi-v1.yaml)

## 1. Purpose

Add named Locations to group Venues for selection. This replaces the current
practice of relying on local knowledge or adding place names to Venue names
when a Venue is outside the Cambridge area. The feature covers Location
management, Venue association, Group defaults, Poll filtering and eventual
removal of the legacy `out_of_town` field.

The implementation is divided into nine tickets in
`.scratch/locations/issues/`. The feature brief and acceptance detail are in
`.scratch/locations/spec.md`.

## 2. Domain model

A Location has a stable ID, a name and an optional map URL. It groups Venues; it
does not represent a Venue or a Group. Each Venue references one Location by
ID. A Group may optionally reference a default Location, which is a preference
for Poll setup and does not constrain the Venues available to the Group.

Location names are unique across the Location collection after trimming
surrounding whitespace and Unicode case folding. The normalized name `all` is
reserved. Venue names use the same normalization and reserved name, but are
unique only among active Venues in the selected Location. The same Venue name
may appear in different Locations. Tombstoned Venues do not block reuse of a
name. Editing a record excludes that record from its duplicate check.

## 3. Location lifecycle and authorization

Location create, edit and delete operations are available to callers with the
global `canEditLocations` permission and implicitly to site administrators.
Last Orders is the authorization boundary. Public reads omit tombstoned
Locations from ordinary discovery. Deletion sets a tombstone and retains the
Location's ID and details so existing Venue and Group references continue to
resolve. A tombstoned Location cannot be assigned to a Venue or Group.

The Location management page is a top-level tab visible to site administrators
and callers with `canEditLocations`. It supports creating, editing and
tombstoning Locations. E2E coverage exercises all three operations.

## 4. Venue and Group behavior

The Venue contract uses `location_id` as the Location reference. Venue create
and edit flows require an active Location for newly supplied assignments. A
legacy omitted or null assignment remains readable and creatable during rollout;
omitted PATCH fields do not erase an existing assignment. Venue names are
trimmed and Unicode-casefolded, `all` is reserved, and active names are unique
within an active Location. A tombstoned Venue does not reserve a name.

The Venue list endpoint accepts `location_id` and combines it with Venue type,
name and pagination. Unknown or tombstoned Location IDs produce
an empty result consistently with the Location-aware contract.

The Group properties API allows authorised Group administrators and global
administrators to set or clear a Group's default Location. The settings
resource uses merge-patch semantics, so omitted properties remain unchanged and
`null` clears an optional value. A configured default must identify an active
Location.

The Meet Complete Template is a separate optional `meet_complete_template`
string on `groups/{group_id}`. It is UTF-8 text, is omitted from settings
responses when unset, and is deleted from Firestore when a patch sends `null`.
Patches preserve unrelated Group fields and email generation remains outside this
feature.

Group rename is outside this feature. The Group ID remains stable and this CDD
does not introduce rename API or persistence behavior.

## 5. Poll selection

Poll setup has a Location selector beside Venue type. It lists active Locations
by name and has a distinct first option, “All locations,” which is a UI
sentinel and never a Location ID. Initially this option is selected. Selecting
a Location filters candidate Venues by its ID through the Venue list API.

The Add Venue dialog loads all matching pages and applies Venue feature filters
locally. These filters are not part of the Venue list API; see
[ADR-0012](../adr/0012-api-architecture.md#121-public-discovery).

A later ticket loads the default Group's default Location and preselects it when
it is active. If the default is unset, missing or tombstoned, Poll setup falls
back to “All locations.” E2E journeys cover the all-Locations view, switching
between Locations with different Venues, and the default selection behavior.

## 6. Data transition

After Location creation and Venue association are available, a manually run
one-off script assigns all existing Venues to the operator-supplied Cambridge
Location ID. The script must not guess the ID, create the Location, or modify
unrelated fields. The migration is deliberately a manual release step.

The `out_of_town` field remains during the transition. A final ticket removes it
from the frontend, API, projections, persistence mapping and data contract once
the backfill is complete. Location references become the sole location
classification.

## 7. Implementation sequence

1. Location collection, CRUD/tombstone API, permission, management UI and E2E.
2. Venue-to-Location association and editing UI.
3. Admin Group property editing for the default Location, with API and E2E
   coverage. Group rename is not implemented.
4. Manual Cambridge Location backfill script.
5. Confirm/update Venue list filtering by `location_id`.
6. Poll Location selector and location-specific candidate lists, with E2E.
7. Default the Poll Location from the startup-selected Group, with E2E updates.
8. Frontend and backend normalized-name validation for Locations and Venues.
9. Remove `out_of_town` after backfill.

Each ticket's acceptance criteria are recorded in the corresponding issue file.
