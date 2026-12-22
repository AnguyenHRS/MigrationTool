# Study: OPERA V5 Sales & Catering → OPERA Cloud OSEM migration

Status: **study / pre-build**. Researched 2026-12-11 against Oracle OXI schemas and the OHIP
REST specs, release **26.4.0.0**. Nothing in this document has been tested against a live
environment yet. Items marked **[VERIFY]** are assumptions that must be confirmed in UAT
before code depends on them.

Target: add S&C (blocks with catering, events, event resources, menus, items, notes,
revenue) to the existing Go migration tool (OPERA V5 → OPERA Cloud). Follow the tool's
existing conventions (extract → SQLite staging → mapping → OHIP post → read-back →
reconcile). Do not copy the structure of the HRS PMS Migration Tool.

---

## 1. Summary

- **OXI covers only part of S&C.** Blocks, events and items booked on events can be
  extracted as OXI XML. **Event menus, menu items and all catering configuration have no
  OXI message** and must be extracted from the V5 database with SQL.
- **OHIP covers all of it on the Cloud side**: configuration (`evm/config/v1`, 138 ops),
  events and resources (`evm/v1`, 45 ops), blocks (`blk/v1`, `blk/async/v1`), activities
  (`act/v1`).
- **Biggest risk:** Oracle's guide says attaching a menu via `PUT eventsResources` cannot
  change the menu's configuration, price or attendee count. Per-event custom menu prices
  and attendees from V5 probably need a second call (`changeEventResourceByMenu`).
  **[VERIFY]**

---

## 2. Source side: what V5 can export

### 2.1 OXI schemas relevant to S&C

Source: https://docs.oracle.com/cd/E91116_01/index.html (schemas under `/schemas/`).

| S&C object | OXI schema | Content | Gaps |
|---|---|---|---|
| Blocks | `allotment.fidelio.6.0.xsd` (+ "Block XML Specifications.pdf") | Block header, grid, catering flag | — |
| Events | `event.fidelio.4.0.xsd` | See 2.2 | No menus, menu items or items |
| Items booked on events | `inventroyitems.fidelio.1.0.xsd` (Oracle's spelling) | See 2.3 | Bookings only, no item config |
| Activities | `activity.fidelio.4.0.xsd` | Sales activities | — |
| Function space availability | `functionspaceavailability.opera.1.0.xsd` | Availability query | Not needed for migration |
| Catering revenue | `cateringrevenue.fidelio.1.0.xsd` | Revenue messages | Check if useful **[VERIFY]** |
| Event menus / menu items | **none** | — | SQL extract |
| Catering config (menus, menu items, menu classes, item classes, items, function spaces, setup styles, rental codes, revenue types/groups, event types) | **none** | — | SQL extract or rebuild in Cloud |

### 2.2 `event.fidelio.4.0` structure (namespace `event.fidelio.4.0`)

- Root `Event`, attribute `actionType`: `NA | NEW | CHANGE | DELETE | SYNC_ONE | SYNC_ALL`
- `HotelReference` (`chainCode`, `hotelCode`)
- `AllotmentId` (`mfAllotmentCode`, `mfAllotmentId`, `mfResortAllotmentId`) → link to block
- `MainEvents/MainEvent`:
  - `CateringEvent`: `EventId` (`hotelCode`, `eventId`, `resortEventId`), `groupName`,
    `attendees`, `actualAttendees`, `setAttendees`, `attendeesType`, `doorCard`,
    `displayDoorCard`, `startDate`, `endDate`, `earliestStart`, `latestEnd`, `evName`,
    `evStatus`, `evType`, `guaranteed`, `masterEvent`, `room`, `roomSetup`, `setupTime`,
    `setdownTime`, `dontMove`, `turnToStatus`, `waitlist`, `wlIgnore`, `inspected*`,
    `pkgName`, `packageCode`, `pkgExpAttendees`, `pkgGuaAttendees`, `pkgActAttendees`,
    `forecastRevenueOnly`, `excludeFromForecast`, `currencyCode`, `fbAgendaId`,
    `EventNotes/EventNote` (`noteCode`, `noteTitle`, `notes`, `orderBy`),
    `EventRevenues/EventRevenue` (`revType`, `revGroup`, `expectedRevenue`,
    `guaranteedRevenue`, `forecastRevenue`, `billedRevenue`, `actualRevenue`, costs,
    `custom`, `flat`, `ignoreForecast`, `pkgRevenue`, `orderBy`, `fsRateCode` …),
    `EventRevenueSummaries`
  - `LinkedEventId` with attribute `linkType`: `SUBMASTER | ALTMASTER | NEWSUBMASTER`
  - `EventReservation` (function space booking): `room`, `roomType`, `roomClass`,
    `setupCode`, `setupDesc`, `setupTime`, `setdownTime`, `rateCode`, `rateAmount`,
    `fixedRate`, `discountAmount`, `discountPercentage`, `discountReasonCode`,
    `attendees`, `beginDate`, `endDate`, `shared`, `noisy`, `dontMove`, `pkgName`
  - `SubEvents/CateringEvent` (0..n)
  - `AlternateEvents/AlternateEvent`: `EventId`, `rateCode`, `room`, `setupCode`,
    `shared`, `rateAmount`, `eventName`

### 2.3 `inventroyitems.fidelio.1.0` structure (namespace `InventoryItems.fidelio.1.0`)

- Root `ReservedInvItems`, attribute `messageType` (required)
- `HotelReference`, `beginDate`, `endDate`
- `ItemReservations/ItemReservation` (items on room reservations)
- `ItemAllotments/ItemAllotment` (items on blocks)
- `ItemEvents/ItemEvent`: `eventId`, `resortEventId`, `InvItems`, attribute `actionType`
  (`NA | NEW | CHANGE | DELETE | SYNC`)
- `InvItem`: `item` (code, required), `quantity`, `beginDateTime`, `endDateTime`,
  `setUpTime`, `setDownTime`; attributes `type`, `deductInventory`
- **No** item class, department or price.

### 2.4 OXI extraction notes

- OXI messages are normally triggered by business events (on change). A bulk extract
  needs a resync. The event schema accepts `SYNC_ONE` / `SYNC_ALL`.
  **[VERIFY]** that a V5 OXI resync actually emits event and item messages, and how (per
  block? whole property?).
- **[VERIFY]** which OXI interface/parameters are needed in V5 for S&C messages (there is
  an OXI parameter to send catering-only blocks).

### 2.5 SQL extraction (menus, menu items, config)

V5 S&C table names were **not confirmed** from public docs. Discover them first:

```sql
SELECT table_name, num_rows
FROM   all_tables
WHERE  owner = 'OPERA'
AND   (table_name LIKE 'GEM%' OR table_name LIKE '%EVENT%' OR table_name LIKE '%MENU%')
ORDER  BY 1;
```

Then, per property, count: events by status and by start date (past/future), events with
menus, events with items, menus and menu items in config, items in config, function
spaces. This decides scope.

---

## 3. Target side: OHIP APIs

Specs: https://github.com/oracle/hospitality-api-docs →
`rest-api-specs/property/v1/{evm,evmcfg,evmasync,blk,blkcfg,blkasync,act,actcfg}.json`.
Generate clients **only** for the operations listed below.

### 3.1 Configuration — `evm/config/v1` (`evmcfg.json`)

Prefer the `/upsert/...` operations where they exist (re-runnable loads).

| Object | Read | Create | Upsert |
|---|---|---|---|
| Event types | `getFunctionSpaceEventTypes` GET `/cateringEventTypes` | `postFunctionSpaceEventTypes` | `changeUpsertFunctionSpaceEventTypes` PUT `/upsert/cateringEventTypes/{eventTypeCode}` |
| Function spaces | `getFunctionSpaces` GET `/hotels/{hotelId}/functionSpaces` | `postFunctionSpaces` | — |
| Function space config (valid rental + setup codes) | `getFunctionSpaceConfig` GET `/hotels/{hotelId}/functionSpaces/{code}/configurations` | — | — |
| Function space types | `getFunctionSpaceTypes` | `postFunctionSpaceTypes` | — |
| Function space locations | `getFunctionSpaceLocations` | `postFunctionSpaceLocations` | `changeUpsertFunctionSpaceLocations` |
| Setup styles | `getFunctionSpaceSetupStyles` | `postFunctionSpaceSetupStyles` | `changeUpsertFunctionSpaceSetupStyles` |
| Rental codes | `getCateringRentalCodes` | `postCateringRentalCodes` | `changeUpsertCateringRentalCodes` |
| Revenue types | `getRevenueTypes` | `postRevenueTypes` | `putUpsertRevenueTypes` |
| Revenue groups | `getRevenueGroups` | `postRevenueGroups` | — |
| Item classes | `getItemClasses` | `postItemClasses` | `putUpsertItemClasses` |
| Inventory items (property) | `getInventoryItems` GET `/hotels/{hotelId}/inventoryItems` | `postInventoryItems` | `putUpsertInventoryItems` |
| Inventory item templates (chain) | `getInventoryItemTemplates` GET `/inventoryItems` | `postInventoryItemTemplates` | — |
| Item pools | `getItemPools` | `postItemPools` | `putUpsertItemPools` |
| Daily item quantities | `getDailyInventoryItems` | — | `putDailyInventoryItemQuantities` |
| Menu classes | `getCateringMenuClasses` GET `/hotels/{hotelId}/cateringMenuClasses` | `postCateringMenuClasses` | `putUpsertCateringMenuClasses` |
| Menu item classes | `getCateringMenuItemClasses` | `postCateringMenuItemClasses` | `putUpsertCateringMenuItemClasses` |
| Menu items | `getCateringMenuItems` GET `/hotels/{hotelId}/cateringMenuItems` | `postCateringMenuItems` | `putUpsertCateringMenuItems` |
| Menus | `getCateringMenus` / `getCateringMenu` | `postCateringMenus` | `putUpsertCateringMenus` |
| Meal types, servings, containers | `getMealTypes`, `getCateringServings`, `getCateringContainers` | `post…` | — |
| Catering packages | `getCateringPackages` | `postCateringPackages` | — |
| Event codes (templates) | `getEventCodes` | `postEventCodes` | `changeUpsertEventCodes` |
| Event forecasts | `getEventForecasts` | `postEventForecasts` | `putUpsertEventForecasts` |

Body roots: `postCateringMenus` → `menuList`; `postCateringMenuItems` → `cateringMenuItems`;
`postInventoryItems` → `items`.

### 3.2 Events and resources — `evm/v1` (`evm.json`)

| Purpose | Operation | Method + path |
|---|---|---|
| Create event(s) | `postEvents` | POST `/events` |
| Read one event | `getEvent` | GET `/hotels/{hotelId}/events/{eventId}` |
| Search events | `getEventsOneHotel` | GET `/hotels/{hotelId}/events` |
| Update event | `changeEvents` | PUT `/hotels/{hotelId}/events/{eventId}` |
| Delete event | `deleteEvents` | DELETE `/hotels/{hotelId}/events/{eventId}` |
| Read event resources | `getEventsResources` | GET `/hotels/{hotelId}/eventsResources` |
| Add menus / items to events | `changeEventsResources` | PUT `/hotels/{hotelId}/eventsResources` |
| Update one menu resource (price, attendees?) | `changeEventResourceByMenu` | PUT `/eventResource` **[VERIFY]** |
| Add menu items to a booked menu | `postMenuItemsToBookedMenu` | POST `/hotels/{hotelId}/events/{eventId}/menus/{menuId}/menuItems` (body `menuItemIds[]`, required) |
| Quick insert resources | `postQuickInsertResources` | POST `/hotels/{hotelId}/events/{eventId}/eventResources/{quickInsertId}` |
| Alternate events | `manageAlternateEvents` | PUT `/alternateEvents` |
| Copy event notes | `copyEventNotes` | PUT `/hotels/{hotelId}/events/{eventId}/notes/copy` |
| Catering packages on block | `postCateringPackage` | POST `/blocks/{blockId}/cateringPackages` |
| Event postings (actuals) | `getCateringEventPostings` / `manageCateringEventPostings` | `/hotels/{hotelId}/events/{eventId}/cateringEventPostings` |
| Function space availability | `getFunctionSpaceAvailability` | GET `/hotels/{hotelId}/functionalSpace` |
| Read-back / reconcile | `getCateringEventChanges`, `eventChangesByDateTime` | — |

`postEvents` body (`event` → `eventDetails[]`) carries in one payload:
`eventDetail` (name, `eventType`, `eventTimeSpan`, `eventStatus`, `attendees`
{expected, guaranteed, actual, set, billed, package*}, `doorcard`, `masterEvent`,
`subEvent`, `alternateEvent`, `waitlisted`, `notMoveable`, `loudEvent`, …),
`functionSpaceInformation` (`functionSpaceCode`, `setupCode`, `setupTime`,
`setdownTime`, `rentalCode`, `rentalAmount`, `discountPercentage`, `shareable`),
`eventResources[]` (`resourceType`, `quantity`, `unitPrice`, `rentalCode`,
`eventResourceNotes`, `custom`, `packaged` …), `eventNotes[]`, `eventBlockInfo`
(`blockIdList`), `eventRevenues.eventRevenueInformation[]`, `subEventsDetail[]`,
`altEventsDetail[]`, `masterEventDetail`, and `processInstructions`
(`overrideCapacity`, `overbook`, `shareable`, `overrideMaxgroups`, `waitList`,
`warnFunctionSpace`, `quickEvent`).

`changeEventsResources` body (`manageEventsResources`): `eventDetails`,
`eventItems.eventItemInfo[]` (+ `includedInPackage`, `critical`),
`eventMenus.eventMenuInfo[]` (+ `includedInPackage`, `critical`).
Event menu (`eventMenuType`): `basicInfo` (incl. `menuId`, `attendees`, `salesPrice`,
`multiChoice`, `consumptionBased`, `discountPercentage`), `revenues[]`, `menuItems[]`.

### 3.3 Blocks — `blk/v1`, `blk/async/v1`

- Blocks must exist before events. Oracle's guide requires the block to have an active
  **Catering Status** and **Catering Attendees** populated.
- `startChangeCateringStatusProcess` POST `/hotels/{hotelId}/blocks/{blockId}/cateringStatus`
  (+ GET `…/cateringStatus/{requestId}`) for catering status changes.
- Block status codes: GET `blk/config/v1/blockStatusCodes`.

### 3.4 Activities — `act/v1`

`postActivities` POST `/hotels/{hotelId}/activities`, `getActivities`, `putActivities`.
In scope only if the property wants sales activities migrated.

### 3.5 Prerequisite checks (run before any post)

- OPERA Controls active (check with `ent/config/v1/settings?hotelId={h}&parameterNameWildCard=…`):
  `BUSINESS BLOCK`, `CATERING EVENTS`, `EVENT RESOURCES` (and `EVENT PACKAGES` if used).
- Licence: OSEM **Standard vs Premium**. Premium-only features include multi-choice menus
  and item templates. **[VERIFY]** what the target property has.
- `postEvents` mandatory fields (Oracle guide): `eventType`, `eventStatus.status.code`,
  `eventTimeSpan.startDateTime`, `eventTimeSpan.endDateTime`, `attendees.expected`. With a
  function space: valid `rentalCode` and `setupCode` (from `getFunctionSpaceConfig`).
- Note: the published spec marks very few fields as required; rely on UAT behaviour, not
  the spec, for validation rules.

---

## 4. Known risks and open questions

1. **Menu price / attendees per event.** `PUT eventsResources` can't change a menu's
   configuration, pricing or attendees. Test `changeEventResourceByMenu` for this.
   **[VERIFY]**
2. **Custom (ad-hoc) menu items** on V5 events: does OSEM accept them via API?
   **[VERIFY]**
3. **Function space and item clashes** on load: decide when to use `overbook`,
   `overrideCapacity`, `shareable`, `waitList`.
4. **Item inventory deduction** (`deductInventory`) may block loads when Cloud item
   quantities are lower than V5. Load item quantities before events.
5. **Scope:** future/open events only, or history too? Postings/actuals only for history.
6. **Revenue:** forecast vs resource-level revenue depends on the EVENT RESOURCES setting
   in Cloud; V5 forecast figures may be recalculated by Cloud. **[VERIFY]**
7. **Master / sub / alternate events:** create master first, then subs with
   `eventLink` / `masterEventId`. **[VERIFY]** whether one `postEvents` with
   `subEventsDetail` works better.
8. **IDs change.** V5 event IDs become new Cloud event IDs. Keep a cross-reference table,
   as for profiles and reservations.
9. **V5 table names** for menus and config are unknown until the discovery query runs.

---

## 5. Load order

1. **Prerequisite checks** (section 3.5). Stop on failure.
2. **Configuration** (if not already built by the implementation team): revenue groups →
   revenue types → event types → function spaces / setup styles / rental codes (usually
   already configured; map codes instead of creating) → item classes → inventory items →
   item quantities → menu classes → menu item classes → menu items → menus → catering
   packages.
3. **Accounts and contacts** (profiles) — existing tool feature.
4. **Blocks** with catering status and catering attendees.
5. **Events**: master events → sub events → alternate events.
6. **Resources**: items → menus → menu items on booked menus → per-menu price/attendee
   updates.
7. **Notes and revenue** (if not sent inline with `postEvents`).
8. **Postings / actuals** — only if history is in scope.
9. **Read-back and reconcile** (section 7).

---

## 6. Suggested staging tables (follow the tool's existing SQLite conventions)

Use the tool's existing `post_log`, `id_xref` and `recon_result` patterns. New source
tables (names are suggestions):

| Table | Key | From |
|---|---|---|
| `source_event` | V5 event id | OXI `event.fidelio.4.0` |
| `source_event_space` | V5 event id | OXI `EventReservation` |
| `source_event_note` | event id + order | OXI `EventNote` |
| `source_event_revenue` | event id + revType | OXI `EventRevenue` |
| `source_event_item` | event id + item + begin time | OXI `ItemEvent/InvItem` |
| `source_event_menu` | event id + menu id | SQL |
| `source_event_menu_item` | event id + menu id + menu item id | SQL |
| `source_cfg_menu`, `source_cfg_menu_item`, `source_cfg_item`, … | code | SQL |
| `target_event`, `target_event_resource` | Cloud event id | read-back via `getEvent` / `getEventsResources` |

Mapping objects to add: event type, event status, function space (room), setup style,
rental code, revenue type, item code, menu, menu item, note code.

---

## 7. Reconciliation checks (sign-off)

- Event counts by status and by start month, V5 vs Cloud.
- Per event: name, type, status, start/end, function space, setup, attendees
  (expected/guaranteed), rental amount.
- Resource counts per event (items, menus, menu items) and quantities.
- Revenue totals per event and per revenue type (expected, guaranteed, forecast).
- Events still linked to the right block.
- Events missing in Cloud with the reason from `post_log`.

---

## 8. Build phases for Claude Code

Each phase: plan first, UAT only, run tests, commit. **Never post to production.** Do not
change existing profile/reservation code paths unless the phase says so.

| Phase | Deliverable | Acceptance check |
|---|---|---|
| S0 | Discovery: run the SQL in 2.5 on a V5 test DB; capture sample OXI event + item XML for one block; build one event by hand in UAT (function space, menu, items, note) and save `getEvent` + `getEventsResources` JSON as golden files | Samples in `testdata/sc/`; table list recorded in `docs/sc-v5-tables.md` |
| S1 | Generate OHIP client for the operations in section 3 only | Client builds; read-only GETs work against UAT |
| S2 | Prerequisite checker (3.5) as a command | Reports each control and licence feature as OK / missing |
| S3 | OXI event + item XML parser → `source_event*` tables | Parses all samples; counts match the XML |
| S4 | SQL extract for menus, menu items and config → `source_*` tables | Row counts match V5 |
| S5 | Mapping for S&C codes, validated against Cloud config | Unmapped codes reported, never sent as "" |
| S6 | Transform: event → `postEvents` JSON; resources → `changeEventsResources` JSON | Golden-file tests match the hand-built UAT event |
| S7 | Post to UAT: blocks with catering status → events → resources, with `post_log` and `id_xref` | 5 events posted; re-run creates no duplicates |
| S8 | Menu price/attendee update (`changeEventResourceByMenu`) | Cloud menu price and attendees equal V5 for test events |
| S9 | Read-back + reconcile (section 7) | Recon report shows all fields matched for test events |
| S10 | (Optional) configuration load via `/upsert` operations | Re-runnable; no duplicates |

---

## 9. References

- OXI documentation and schemas: https://docs.oracle.com/cd/E91116_01/index.html
  - https://docs.oracle.com/cd/E91116_01/schemas/event.fidelio.4.0.xsd
  - https://docs.oracle.com/cd/E91116_01/schemas/inventroyitems.fidelio.1.0.xsd
  - https://docs.oracle.com/cd/E91116_01/docs/Block%20XML%20Specifications.pdf
- OHIP REST specs: https://github.com/oracle/hospitality-api-docs (`rest-api-specs/property/v1/`)
- OHIP Meetings and Events implementation guide:
  - https://docs.oracle.com/en/industries/hospitality/integration-platform/maeig/t_create_event_with_function_space.htm
  - https://docs.oracle.com/en/industries/hospitality/integration-platform/maeig/t_add_a_catering_menu_to_an_event.htm
  - https://docs.oracle.com/en/industries/hospitality/integration-platform/maeig/t_add_an_item_to_an_event.htm
  - https://docs.oracle.com/en/industries/hospitality/integration-platform/maeig/t_add_a_catering_package_to_a_block.htm
- OPERA Cloud user guide, Event Resources:
  https://docs.oracle.com/en/industries/hospitality/opera-cloud/24.4/ocsuh/ch_osem_about_event_resources.htm
- OPERA 5 help, Managing Catering Events:
  https://docs.oracle.com/cd/E98457_01/opera_5_6_core_help/about_events.htm
