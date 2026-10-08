# HRS PMS Migration Tool — Reverse-Engineering Report

Oct 6, 2026

> This is an evidence record of the original tool. Where it differs from docs/decisions.md
> (stack, secrets in the OS keychain, sell limits, card handling), decisions.md wins. In this
> repo the mapping files live in `mapping/` (flat), not `mapping/fidelio.5.0/`.

The tool is a .NET/WPF desktop app that parses OPERA V5 OXI XML exports, maps codes through JSON mapping files, stages everything in SQLite, and pushes it to OPERA Cloud through about 50 OHIP REST endpoints. This report rebuilds its design from the AmariPRD (hotel AJM) folder: config, 108 log files, 44 mapping files, the 1.6 GB SQLite DB (128,500 logged HTTP calls) and the OXI XML files.

## At a glance

```
OPERA V5 (OXI XML files)        44 mapping files (JSON)
          |  load + validate               |  edit on screen 3
          v                                v
+------------------------------------------------------------+
| HRS PMS Migration Tool (.NET / WPF, one file at a time)    |
|  Screens 1-5 (ViewModels)    Fidelio50Migration            |
|  CloudMappings + catalogue   OperaClientWrapper (OAuth)    |
+------------------------------------------------------------+
          | state + audit                  | HTTPS, Bearer + x-app-key
          v                                v
SQLite data.db (RawFile, Profile,   OPERA Cloud via OHIP REST
Reservation, HttpRequest)           (CRM, RSV, BLK, INV, ARS, LOV)
```

Everything flows one way: XML in, JSON out to OHIP. The SQLite file is both the work queue and the only record of what was sent.

## Technical design

The app is a single-process, single-threaded WPF desktop tool (v1.0.4.41, root namespace `HrsOperaMigrationTool`) that runs one file at a time and keeps all state in a local SQLite file. Everything below comes from the exe metadata, stack traces and log class names.

| Layer | What it uses | Evidence |
| --- | --- | --- |
| UI / MVVM | WPF, Caliburn.Micro, MaterialDesign, MahApps.Metro, AvalonDock | Embedded Costura DLLs; `*ViewModel` classes |
| DI / config | Ninject, Microsoft.Extensions.DependencyInjection, JSON `config/general.cfg` | `Bootstrapper` log lines |
| HTTP / resilience | `HttpClient` + Polly, NSwag-generated OHIP clients per module (`Ohip.Crm.Client`, `Ohip.Rsv`, `Ohip.Blk`) | `ApiException`, `PostProfileAsync`, types `Profile2`/`Profile3`, `CreateReservation3` |
| Mapping | AutoMapper (DTO ↔ DTO) + `CloudMappings` (JSON code-mapping files) | `Fidelio50OhipMapping`, `CloudMappings.loadFromFile` |
| Persistence | SQLite via NHibernate / FluentNHibernate | `SQLite.Interop.dll`, FK names like `FK8B3A6383…` |
| Logging | NLog (+ in-app NLog viewer) | `NlogControlViewModel` |
| Other | BouncyCastle (credential encryption), NPOI / ExcelDataReader (ledger and CSV imports), SharpZipLib, licence check per property | `LicenseService`, `license.key` |

**Screens (ViewModels).** The five screens you described map to these classes:

1. Connection → `ApiConfigViewModel`: OHIP URL, client ID/secret, app key, enterprise ID, hotel ID, block defaults.
2. Validate XML → `InitializationViewModel` (scan folder, load files into `RawFile`) and `ValidationViewModel` (deserialize + dry-run conversion).
3. Mapping → `MappingControlViewModel`: loads cloud LOVs and edits the 44 JSON files.
4. Validate with mapping → `ValidationViewModel` again, now resolving every code against the mappings and cloud LOVs.
5. Post → `MigrationViewModel`, which drives `Fidelio50Migration` (business logic) and `OperaClientWrapper` (all HTTP).

The exe also contains screens not used at Amari: `FixProfileViewModel`, `FixReservationViewModel`, `StatisticsViewModel`, AR / Guest / Deposit ledgers, Deposit and Cancellation schedules, Out-of-Order / Out-of-Service, and an `OSEMViewModel` for events, catering menus and inventory items. `WorkflowState` in the config records which screen the wizard reached (3 now, 5 during the posting runs).

**This migration in numbers (11–21 May 2026).**

| Measure | Value |
| --- | --- |
| Migration runs logged | 71 (UAT `mtcy2ua…oc-test.com` first, then PROD `mtcy2pr`) |
| Raw OXI files loaded | 17,904 (13,481 profile, 4,423 reservation) |
| Profiles in DB | 11,254 — 11,209 created and updated OK, 40 failed |
| Reservations in DB | 1,891 — 1,862 OK, 28 failed, 1 pending |
| Rates, packages, blocks, AR ledger, events | 0 rows: not migrated by this tool at Amari |
| HTTP calls logged | 128,500 (6.4% non-2xx) |
| Throughput | about 4.6 s per profile (500 files in about 38 min) and about 13 s per reservation |

Operators split the work into batches of about 500 files (folders `ActiveProfile`, `AccountProfile`, `FutureReservation`, `Topup_1`, `Final`) and moved files into `Successful`, `Failed` and `UsedFile` by hand.

## Processing pipeline

Each run has four stages: initialise from the cloud, process every file one by one, run five post-processing phases, then optionally sync cancellations. Profiles must be posted before reservations, because reservations look up profile IDs in SQLite.

**Stage 1 — Initialisation (once per run, about 50 GET calls).**

1. Get an OAuth token: `POST /oauth/v1/tokens`, `client_credentials` grant, scope `urn:opc:hgbu:ws:__myscopes__`, `enterpriseId` required. The token is cached until expiry and refreshed under a lock ("Another thread is already refreshing token").
2. Load cloud reference data: business date, transaction codes, alert codes, rate classes, categories and plans, packages, guarantee codes, payment types and methods, rooms, room types, market and source codes, source groups, phone types, languages, inventory items, ID types, membership types and levels, note types, deposit and cancel policies, block owners, departments, transport types, commission codes, profile restriction reasons, revenue buckets, block rate override reasons.
3. Load each JSON mapping file and check that every target key exists in the cloud list. A failure aborts with "Prepare … mappings…FAILED. Operation aborted."

**Stage 2a — Profile file (`ajm.profile.<id>.xml`).**

1. Deserialize the XML into `Dto.Source.ReservationFidelio50` classes and validate it.
2. Search for a duplicate in the cloud: `GET /crm/v1/profiles?profileName=<surname>&givenName=<first>[&communication=<email>]&profileType=<type>&hotelId=AJM&limit=1`.
3. If found, take its ID and update it. If not, `POST` create (`Created Profile ID`), then immediately `PUT` a full update.
4. Company, travel agent and group profiles: optionally create an AR account (`GET /ars/v1/accounts?accountNo=` then `POST /ars/v1/hotels/AJM/accounts`, type `DFT`), a commission account and cashiering (routing) details.
5. Preferences: `GET /crm/config/v1/hotels/AJM/preferences` (all 281 codes in 6 groups), then `POST /crm/v1/profiles/{id}/preferences`.
6. Write `Profile` (SrcId → DstId, status) and `HttpRequest` rows to SQLite.

**Stage 2b — Reservation file (`ajm.reservation.<id>.xml`).**

1. Deserialize and convert to `HotelReservationType` in 17 logged steps: arrivals, departures, booking medium, fixed charges, external references, preferences, room stay / guarantee / payment, comments, credit cards, room rates, guests, transportation, UDFs, traces, alerts, inventory items, payment windows.
2. Resolve the main profile: SQLite first (by V5 `mfResortProfileID`), then the cloud. Fill `stayProfiles` for company, agent and group profiles from their DstIds.
3. If `CheckAndIncreaseAvailabilityForReservations` is on, read `inventoryStatistics` and raise the room-type sell limit (`PUT /inv/v1/hotels/AJM/sellLimits`, +`SellLimitValue`) when there is no availability.
4. Not in DB: `POST /rsv/v1/hotels/AJM/reservations` ("CREATE RESERVATION"). Already in DB: go straight to update.
5. `GET` the reservation to read its confirmation number, then build packages from the XML `RateServices`/`Services` through `PackageProductMapping`.
6. Update attached guests: for each profile on the booking, `GET` the cloud profile, merge the XML into it and `PUT` it back.
7. `PUT` the reservation ("UPDATE RESERVATION") with packages, block link and the UDF stamps. A second `PUT` adds routing instructions when the XML has `RouteToProfiles`.

**Stage 3 — Post-processing phases (end of every run).**

1. Profile relations (`ExtendedProfileRelationshipProcessing`).
2. Combine shares V1: rebuild share reservations recorded in the `CombineShares` table.
3. Profile memberships: `PUT` each profile again with its membership list.
4. Link reservations to blocks: `GET /blk/v1/blocks?blockCode=`, `GET …/availability`, `PUT …/allocationRange`, then `PUT` the reservation with `reservationBlock`. Failures go to `MigrationErrors.txt` under `LinkReservationsToBlocks`.
5. Check-in and room assignment for in-house reservations (`CheckIn` / `AssignRoom`).

**Stage 4 — "Request sync reservation cancellation".** An optional step that cancels cloud reservations no longer active in V5. It failed in 43 of 49 runs.

## OHIP API catalogue

At Amari the tool called 49 distinct OHIP operations. Ten of them carry 99% of the traffic. Every call sends `Authorization: Bearer`, `x-app-key` and `x-hotelid`. The counts below come from the SQLite `HttpRequest` table (15–21 May; earlier UAT calls were not kept).

| Module | Method + path | Calls | Non-2xx | Used for |
| --- | --- | --- | --- | --- |
| CRM | PUT /crm/v1/profiles/{id} | 30,533 | 1,373 | Profile update (always after create), attached-guest update, memberships |
| CRM | GET /crm/v1/profiles/{id}?fetchInstructions=Address,Communication,Profile,Membership | 23,508 | 0 | Read-modify-write before each PUT |
| CRM | GET /crm/config/v1/hotels/{hotelId}/preferences | 12,028 | 0 | Preference catalogue, re-read for every profile |
| CRM | GET /crm/v1/profiles?profileName=&givenName=&communication=&profileType=&limit=1 | 11,819 | 44 (413) | Duplicate check before create |
| CRM | POST /crm/v1/profiles/{id}/preferences | 11,768 | 0 | Profile preferences (11,181 of them empty) |
| CRM | POST /crm/v1/profiles | 10,419 | 177 | Create guest, company, agent or group profile |
| CRM | PUT /crm/v1/profiles/{id}/cashieringDetails | 8 | 0 | Profile routing codes (RO/RB) |
| CRM | POST /crm/v1/profiles/{id}/commissionAccount | n/a | n/a | Travel-agent commission account (seen in logs) |
| BLK | GET /blk/v1/blocks?blockCode= | 9,902 | 4,918 | Find the block for a reservation |
| BLK | GET /blk/v1/hotels/{h}/blocks/{id}/availability | 69 | 0 | Check block inventory |
| BLK | PUT /blk/v1/hotels/{h}/blocks/{id}/allocationRange | 39 | 35 | Add a room to the block before linking |
| BLK | GET /blk/config/v1/blockStatusCodes/nextStatusCodes | 95 | 0 | Block status transitions |
| RSV | GET /rsv/v1/hotels/{h}/reservations/{id} | 8,081 | 791\* | Confirmation number, read before PUT |
| RSV | PUT /rsv/v1/hotels/{h}/reservations/{id} | 4,456 | 790 | Packages, guests, block link, routing, UDFs |
| RSV | POST /rsv/v1/hotels/{h}/reservations | 2,101 | 222 | Create reservation |
| ARS | GET /ars/v1/accounts?accountNo=&hotelId= | 517 | 0 | AR account exists? |
| ARS | POST /ars/v1/hotels/{h}/accounts | 502 | 0 | Create AR account (`MigrateARNumberInProfiles`) |
| INV | GET /inv/v1/hotels/{h}/inventoryStatistics?reportCode=RoomsAvailabilitySummary | 279 | 0 | Availability per room type and date |
| INV | PUT /inv/v1/hotels/{h}/sellLimits | 67 | 0 | Raise the sell limit when sold out |
| Config | 30 LOV and config GETs (`/lov/v1/listOfValues/…`, `/rsv/config/v1/…`, `/bof/v1/…/businessDate`, `/rtp/v1/packages`, `/fof/config/v1/revenueBucketTypes`) | about 68 each | 68 | Initialisation; the 68 failures are one retry pattern (sourceGroups with `includeInactive/False` gets 400, then the tool retries with `N`) |

\* GET 500 rows repeat the PUT failure text. The tool logs the failed update a second time against the GET, so it counts twice.

The exe also has paths not used here: `/rtp/v1/hotels/{h}/ratePlans` with schedules and negotiated rates, `/rtp/v1/packages`, master and sub-block POST, block restrictions and rate override, catering events, menus and packages, `/csh`, `/hsk` and `/par`. This confirms rate, package and block creation exist in the tool, but the Rate, Package and Allotment tables are empty for this property.

## Local SQLite database

`data/data.db` (1.6 GB) is the tool's state machine. It stores each source file in full, a source-ID → cloud-ID cross-reference per entity, and every HTTP request and response. Re-running a batch is safe because a record with a DstId is updated rather than created again.

| Table | Key | Main columns | Rows (AJM) |
| --- | --- | --- | --- |
| RawFile | Id (GUID) | Filename, Version (`fidelio.5.0`), FileType (Profile / Reservation), Operation (Create / Update), Content (full XML), FileProcessingStatus | 17,904 |
| Profile | SrcId (V5 NAME\_ID) | DstId (cloud profile ID), CreateStatus, UpdateStatus, MembershipData, IsNeedToUpdateMembership, RawFileId | 11,254 |
| Reservation | SrcId (V5 RESV\_NAME\_ID) | DstId, DstConfirmationId, CreateStatus, UpdateStatus, IsShared, CompleteCombineShare, HasRateAmountShare, BlockCode, BlockLinkedStatus, RawFileId | 1,891 |
| HttpRequest | Id | ProfileSrcId / ReservationSrcId / BlockSrcId / RateCode / PackageCode, RequestMethod, EndPoint, Request, Response, HttpResponseCode, StateDescription | 128,500 |
| CombineShares | combineKeyId → Reservation | CombineSharesKey | 0 |
| Allotment | SrcId | DstId, BlockCode, IsNeedToRepeatAllocationRequest, statuses | 0 |
| Rate / Package | RateCode / PackageCode | Content, statuses | 0 / 0 |
| Events, EventItems, EventMenus, EventNotes, EventPackageItem, Menu, MenuClass, MenuItem, MenuItemClass, InventoryItem | various | OSEM / catering migration | 0 |
| ArLedgerData, GuestLedgerData, DepositLedgerData, DepositRulesSchedulesData, CancellationRulesSchedulesData, OutOfOrderData, OutOfServiceData | Id | Columns copied from V5 report exports (Excel/CSV), plus SyncStatus | 0 |

Status values are `Pending`, `Success` and `Failed`. A record moves through `CreateStatus` and then `UpdateStatus`. The pair `Success / Success` means fully migrated. The pair `Failed / Pending` means create failed, so the record will be retried as a create.

The folders `data_backup`, `data_6h48PM`, `data_AfterCompleted_Future_Resv_P1` and `data_AfterCompleted_Final_Topup` are manual DB snapshots taken between phases. They are the only rollback point the tool offers.

## Configuration and mapping files

**Mapping file format.** Every file in `mapping/fidelio.5.0/` has the same shape. The keys of `collection` are **OPERA Cloud codes**, loaded from the cloud LOVs. Each key holds the list of **V5 codes** that map to it:

```json
{ "defaultValue": "DEFAULT", "migrateAsIs": false,
  "collection": { "GEN": ["CCOMMENT", "GEN"], "RES": ["RES"] } }
```

The resolution order, as inferred from behaviour: an explicit mapping first, then the same code if it exists in the cloud, then `defaultValue` (only when `UseDefaultMappingValue` is true, false here), and otherwise an empty string or a validation error ("Request code \[ST\] mapped to empty value!").

| File (selection) | Cloud keys | Keys mapped | V5 codes | Notes |
| --- | --- | --- | --- | --- |
| RatePlanMapping | 774 | 746 | 864 | 119 V5 rates parked under a cloud code `FIX_ME` |
| TransactionCodesMapping | 764 | 756 | 756 | 1:1 |
| HotelPreferencesMapping | 296 | 279 | 279 | Preference codes |
| PackageProductMapping | 9 | 8 | 144 | 136 V5 packages collapsed into `TAX-IAN` |
| RoomsMapping | 306 | 0 | 0 | Identity fallback only |
| MembershipTypesMapping | 66 | 2 | 2 | ONYXREWARDS → ONYXRWD |
| LanguageMappings | 7 | 4 | 13 | E, CS, CT, KR, RU each mapped to both `E` and `EN` (ambiguous) |
| ComissionCodesMapping | 0 | 0 | 0 | Empty, yet profiles carry `18%`; see Errors |
| AddressTypes, BlockStatus, VipStatuses, MembershipLevels, Departments, TransportTypes | various | 0 | 0 | Identity fallback |
| Market (26), Source (27), SourceGroup (7), Guarantee (15), BookingMedium (17), Alerts (38), CommentTypes (7), RoomTypes (14) | as listed | all or most | — | Small 1:1 lists |

**Behaviour switches in `general.cfg`.** The values below are the Amari settings.

| Key | Value | Effect |
| --- | --- | --- |
| OperaApiUrl, HotelId, EnterpriseId, ClientId, СlientSecret, ApiKey, Password | AJM / ONYXTH; secrets encrypted | Connection. Note that the key `СlientSecret` starts with a Cyrillic С (U+0421) |
| GrantType, AuthScope | client\_credentials, `urn:opc:hgbu:ws:__myscopes__` | OAuth |
| MigrationVersion, MigrationSourcesFolder | fidelio.5.0, `D:\HRSMigration\AmariPRD\migration` | Source XML dialect and folder |
| WorkflowState | 3 | Wizard step reached |
| DefaultRatePlanCode, DepartureRatePlanCode, DefaultRateAmount | NORATE, NORATE, 0 | Used when the XML rate code is empty (seen 298 times) |
| ChildBuckets | 0–9, 10–12, 13–15 | Child-age buckets sent with `childAges` |
| PseudoRoomTypes | PF, PM, PI | Flag `pseudoRoom` |
| CheckAndIncreaseAvailabilityForReservations, SellLimitValue, SellLimitPercentage | true, 1, false | Auto-raise the sell limit by 1 room when sold out |
| MigrateARNumberInProfiles, ARDefaultType | true, DFT | Create AR accounts from `mfARNumber` |
| UpdateUDFInReservations | true | Stamp UDFC14 = `AJM-<V5 resv id>` and UDFC15 = `AJM-<7–8 digit V5 number, likely the confirmation no.>` |
| SkipSystemComments | true | Drops SYSTEM comments (PARTY=, RATE\_FIXED=, HOTEL\_DATE=) |
| NoRoomNumberToShareReservation, ShareMigrationVersion | true, 1 | Share handling (combine shares V1) |
| ArrivalDepartureTimeToLocalTime | true | Times converted with an NTP clock (`NtpServer`) |
| DefaultBlockStatus, BlockReservationType, CancelledBlockStatuses, BlocksMigratedByTool | INQ, I GROUP, \[LOS\], false | Block behaviour; blocks were not created by the tool |
| OverwriteCutOverRateAmount, KeepPackagesForDueOuts, DeletePackagesBeforeUpdateReservation | true, false, false | Re-run behaviour |
| DatabaseId, DatabaseKeywordType, CheckExtSystemProfile | ORS, ORS\_ID, false | External-system (ORS) keyword matching |
| DebugMode, UseOpi | false, false | — |

**Two CSV inputs** sit beside the XMLs. `ReservationExtendedData.csv` holds NAME\_ID, RESV\_NAME\_ID, DO\_NOT\_MOVE\_ROOM, PREFERRED\_ROOM\_NO, BUSINESS\_TITLE and SREP\_CODE. `AllotmentExtendedData.csv` holds the block owner codes. Both contain only sample rows here, so they were not used.

## Field mapping: Profile

The mapping below pairs each OXI field with the OHIP field it feeds. It was derived by matching values between 400 stored XML files and the JSON the tool actually posted for them, then checked against the request shapes. GUEST profiles go to `profileDetails.customer`. CORPORATE, TRAVEL and GROUP profiles go to `companyDetails` with `company.companyName` and `profileType` set to Company, Agent or Group.

| OXI (namespace `profile.fidelio.5.0`) | OHIP `POST/PUT /crm/v1/profiles` | Rule |
| --- | --- | --- |
| `Profile/@profileType` | `profileType` | GUEST→Guest, CORPORATE→Company, TRAVEL→Agent, GROUP→Group |
| `Profile/@gender` | `customer.gender` | M / F / U / UNKNOWN → Male / Female / Unknown |
| `IndividualName/nameSur` | `customer.personName[Primary].surname`, or `company.companyName` | `LastNameAllCapitals` option |
| `IndividualName/nameFirst`, `nameMiddle` | `personName.givenName`, `middleName` | — |
| `IndividualName/namePrefix` | `personName.namePrefix` and `nameTitle` | Same value in both |
| `IndividualName/nameTitle` | `personName.nameTitle` | When present |
| `IndividualName/name2` | Alternate name | Over 40 characters is rejected by OHIP |
| `dateOfBirth` | `customer.birthDate` | — |
| `nationality` | `customer.nationality` | — |
| `primaryLanguageID` | `customer.language` | LanguageMappings |
| `mfVipStatus` | `customer.vipStatus` | VipStatusesMapping; empty string when absent |
| `PostalAddresses/PostalAddress/address1..4` | `addresses.addressInfo[].address.addressLine[]` | Nulls are kept in the array |
| `…/city`, `postalCode`, `stateCode` | `address.cityName`, `postalCode`, `state` | — |
| `…/countryCode` | `address.country.code` and `country.value` | — |
| `…/@addressType`, `mfAddressLanguage`, `mfPrimaryYN` | `address.type`, `language`, `primaryInd` | AddressTypesMapping, LanguageMappings |
| `PhoneNumbers/PhoneNumber/phoneNumber`, `@phoneNumberType` | `telephones.telephoneInfo[].telephone.phoneNumber`, `phoneUseType` + `phoneTechType` | PhoneMappings |
| `ElectronicAddresses/ElectronicAddress/eAddress` (`@electronicAddressType=EMAIL`) | `emails.emailInfo[].email.emailAddress` (type EMAIL) | Invalid addresses are skipped with a warning |
| `Documents`/`AllDocuments/Document/docNumber`, `documentCode` | `customer.identifications.identificationInfo[].identification.idNumber`, `idType` | IdentificationTypesMapping (PASS, IDC) |
| `Memberships/Membership/programCode`, `accountID`, `levelCode`, `nameOnCard`, `startDate`, `expireDate` | `profileMemberships.profileMembership[]`: `membershipType`, `membershipId`, `membershipLevel`, `nameOnCard`, `signupDate`, `expireDate` | MembershipTypesMapping (ONYXREWARDS→ONYXRWD); posted in the memberships post-phase |
| `SpecialRequests`/`ResortSpecialRequests/SpecialRequest/requestCode`, `@mfSpecialRequestType` | `preferenceCollection.preferenceType[].preference[].preferenceValue`, group | HotelPreferencesMapping and HotelPreferencesToGroupMapping (SPE→SPECIALS, FEA→ROOM FEATURES, NEW→NEWSPAPR, PRS→SMOKING) |
| `Udfs/Udf/UdfDefinition/pmsColumnName` + `udfValue` | `userDefinedFields.characterUDFs[]` name + value | UDFC10 at Amari |
| `PrivacyOption/mfAllowEMail`, `mfAllowPhone`, `mfAllowSMS`, `mfAllowThirdParty` | `privacyInfo.allowEmail`, `allowPhone`, `allowSMS`, `infoFromThirdParty` | Y/1 → true |
| `mfAllowMail`, `mfAllowHistory` | `mailingActions.active`, `markForHistory` | — |
| `createdDate`, `creatorCode` | `createDateTime`, `creatorId` | Keeps the V5 audit trail |
| `mfARNumber` / `ResortARs` | Separate `POST /ars/v1/hotels/{h}/accounts` (accountNo, type DFT, address id) | `MigrateARNumberInProfiles` |
| `commissionPlanCode`, `mfCommissionCurrencyCode` | `commissionInfoList[].commissionCode`, `currencyCode` | ComissionCodesMapping, which is empty |
| `ProfRoutingInstructions/@routingCode` | `PUT …/cashieringDetails` billingInstructions | RO / RB |
| `corporatePosition`, `mfContactFirst/Last/Account` | Company contact fields | Low volume |
| `mfResortProfileID` | Not sent; it is the SQLite `Profile.SrcId` key | Cross-reference |
| `CreditCards/CreditCard/*` | Not posted on profiles at Amari | Card data stays in the XML and the DB |

Fixed values the tool always adds: `statusCode: Active`, `requestForHotel: AJM`, `markAsRecentlyAccessed: true`, and `registeredProperty` on companies.

## Field mapping: Reservation

One OXI reservation becomes one `POST` with the body `reservations.reservation[0]`, then a `PUT` with the body `reservations[0]` that adds packages, the block and routing. The table was derived by matching values between 300 XMLs and their posted JSON. R = `reservations.reservation[]`, RR = `R.roomStay.roomRates[]`.

| OXI (namespace `reservation.fidelio.5.0`) | OHIP RSV field | Rule |
| --- | --- | --- |
| `reservationID` | `R.externalReferences[]` (idContext PMSID) and UDFC14 = `AJM-<id>` | Also the SQLite `Reservation.SrcId` |
| `ResGuests/ResGuest/ReservationReferences/@type`, `@referenceNumber` | `R.externalReferences[].idContext`, `id` (GUESTID, PMSID, SYNXIS2) | idExtension = leg number |
| `@reservationStatusType` (RoomStay) | `R.reservationStatus`, `computedReservationStatus` | RESERVED→Reserved; INHOUSE handled in the check-in phase |
| `ResGuest/arrivalTime`, `departureTime` (or `checkoutDate`) | `roomStay.arrivalDate`, `departureDate`; `expectedTimes.reservationExpectedArrival/DepartureTime` | `ArrivalDepartureTimeToLocalTime` |
| `RoomStay/roomInventoryCode` | `RR.roomType` | RoomTypesMapping; PseudoRoomTypes set `pseudoRoom` |
| `Rate/rateRoomType` | `RR.roomTypeCharged` | — |
| `RoomStay/roomID` | `RR.roomId` | RoomsMapping (identity); omitted for shares when `NoRoomNumberToShareReservation` |
| `RatePlan/ratePlanCode` | `RR.ratePlanCode` | RatePlanMapping; empty → NORATE |
| `Rate/Amount/valueNum` + `@currencyCode` | `RR.rates.rate[].base.amountBeforeTax`, `currencyCode` | One rate row per rate change (`TimeSpan`) |
| `Rate/TimeSpan/startTime` + `numberOfTimeUnits` | `RR.rates.rate[].start` / `end`, `RR.start` / `end` | — |
| `Rate/Discount/valueNum` | `RR.rates.rate[].discount.amount` | — |
| `Rate/mfAdults`, `mfChildren1..5`, `ReservationChildAges/@childAge` | `RR.guestCounts.adults`, `children`, `childAges[].age` | ChildBuckets; an age outside the buckets is rejected |
| `mfMarketCode` / `marketSegmentCode` | `RR.marketCode` | MarketCodesMapping |
| `mfsourceCode` | `RR.sourceCode` | SourceCodesMapping |
| `RoomStay/mfchannelCode` | `roomStay.bookingMedium` | BookingMediumMapping |
| `GuaranteeInfo/mfGuaranteeType` | `roomStay.guarantee.guaranteeCode` | GuaranteeCodesMapping (DCCG, HOLD, DPPD, DBLK…) |
| `PaymentInstruction/mfPaymentMethod` | `R.reservationPaymentMethods[].paymentMethod` (folioView 1) | PaymentTypesMapping |
| `ResCreditCards/ResCreditCard/CreditCard/creditCardNumber`, `creditCardExpire`, `creditCardHolderName` | `paymentCard.cardNumber`, `expirationDate`, `cardHolderName` | Full PAN sent; see Security |
| `PaymentWindows/PaymentWindow` | Extra `reservationPaymentMethods` with folioView 2–8 | — |
| `ResProfiles/ResProfile/Profile` (GUEST) | `R.reservationGuests[].profileInfo.profileIdList[].id` (cloud ID via SQLite) | Profile fields are also PUT to the profile |
| `ResProfiles/ResProfile/Profile` (CORPORATE / TRAVEL / GROUP) | `RR.stayProfiles[]`: `profileIdList`, `reservationProfileType` Company / TravelAgent / Group | — |
| `ResComments/ResComment/comment`, `mfcommentType`, `commentOriginatorCode` | `R.comments[].comment.text.value`, `type` + `notificationLocation`, `creatorId` | CommentTypes and CommentLocationTypes mappings; SYSTEM comments dropped |
| `SpecialRequests/SpecialRequest/requestCode`, `requestComments` | `R.preferenceCollection[].preference[].preferenceValue`, `description` | HotelPreferencesMapping |
| `ReservationAlerts/ReservationAlert/alertCode`, `alertArea`, `alertDescription` | `R.alerts[].code`, `area`, `description` | AlertsMapping; area Check-In → CheckIn |
| `ReservationTraces/ReservationTrace/traceDate`, `traceDepartment`, `traceText` | `R.traces[].timeInfo.traceOn`, `departmentId`, `traceText` | DepartmentCodesMapping |
| `ReservationFixedCharges/ReservationFixedCharge/transactionCode`, `price`, `quantity`, `frequency`, `beginDate`, `endDate`, `supplement` | `R.fixedCharges[].charge.transaction.code`, `chargeAmount.amount`, `quantity`, `schedule.frequency`, `start`, `end`, `supplement` | TransactionCodesMapping |
| `InventoryItems/InventoryItem/item`, `quantity`, `beginDate`, `endDate` | `R.inventoryItems.item[].item.code`, `quantity`, `timeSpan` | InventoryItemCodesMapping |
| `ArrivalTransport` / `DepartureTransport/transportTime`, `transportComment` | `reservationGuests[].arrivalTransport` / `departureTransport.dateTime`, `comments` | TransportTypesMapping |
| `RateServices/RateService/Service`, `Services/Service` (`serviceInventoryCode`, `ServicePrice`, `quantity`) | PUT only: `reservations[].reservationPackages[]`: `packageCode`, `startDate`, `endDate`, `scheduleList[]`, `consumptionDetails.defaultQuantity` | PackageProductMapping; end date per `ReservationPackageIncludeEndDate` |
| `RoomStay/inventoryBlockCode` | Post-phase `RR.reservationBlock.blockIdList[]` | Block looked up by code |
| `RouteToProfiles/RouteToProfile/@code`, `@folio`, `mfResortProfileID` | Second PUT: `R.routingInstructions[].folio` (payeeId, folioWindowNo, billingCode) | Fails 100%; see Errors |
| `RouteToReservations` | Routing to another reservation | Skipped when `SkipRouteToReservation`; files moved to a routing folder |
| `Udfs` | `R.userDefinedFields.characterUDFs[]` + UDFC14 / UDFC15 stamps | `UpdateUDFInReservations` |
| `@mfShareAction`, `mfImage/numRooms` | Combine-share post-phase; `RR.numberOfUnits` | — |

Fixed values: `sourceOfSale = {sourceType: PMS, sourceCode: AJM}`, `overrideRoomOwnership`, `overrideRotationRoom`, `RR.fixedRate`, `suppressRate`, `commissionable: false`, `roomStayReservation: false`, `preRegistered: false`.

## Error and troubleshooting analysis

Four causes explain most failures. Blocks were missing in the cloud (4,918 lookups). Empty strings were sent for codes that had no mapping (about 1,190 JSON validation errors). Routing instructions were built wrongly (all 715 attempts failed). A null-reference bug kept 1,734 reservation conversions from ever being posted. All of these are fixable in mapping or code; none comes from OPERA Cloud itself.

| # | Symptom (where) | Count | Root cause (evidence) | Fix |
| --- | --- | --- | --- | --- |
| 1 | `BlockInfo is empty in response body` on GET /blk/v1/blocks?blockCode= (LinkReservationsToBlocks) | 4,918 | The V5 block codes (KAY060626X, TRA071026X…) do not exist in the cloud. `BlocksMigratedByTool=false` and the Allotment table is empty. The link phase retries every block reservation on every run | Create the blocks first (manually or with the tool's block migration), or map the codes; record "not found" and skip it on later runs |
| 2 | `JSON Validation Error – Invalid value of: 8}(-[a-zA-Z0-9]{1…` (OPERAWS-GEN01346) on profile PUT/POST and reservation POST | 1,148 crm + 44 rsv | **a)** `commissionInfoList[].commissionCode: ""` in 790 of the failing requests: V5 code `18%` has no entry because ComissionCodesMapping is empty. **b)** `language: ""` on the customer or address in the other 458, where the language code is unmapped. OHIP rejects empty strings that must match a pattern | Map the commission code; never send an empty code (leave the property out) |
| 3 | `DPLRI;201501` on the second reservation PUT, plus RSV11038 "Room Routing requires Transaction or Routing Codes" | 715 + 23 | Every PUT carrying `routingInstructions` failed. All of them had `transactionCode: ""` and the same billingCode instruction repeated 3–8 times for one folio window. So the travel-agent routing (RO/RB from `RouteToProfiles`) never reached the cloud | One instruction per payee and window, with `billingInstructions` only (no empty transactionCodes), or use the routing endpoint |
| 4 | `Object reference not set…` in `toHotelReservationType` → lambda over `ResProfile` (validation) | 1,734 log lines; 296 files in one validation run | A null field on an attached profile. It shows up more often on files with CORPORATE (34% vs 15%) or GROUP (17% vs 6%) profiles. These files never got past validation | Guard nulls in the attached-profile mapping and report the file and field instead of a stack trace |
| 5 | `There are not enough rooms available` (room type and/or house level) on reservation POST/PUT; `No rooms available` on block allocationRange | 136 + 14 + 35 | The auto-sell-limit step raises only the **room-type** limit by 1 and only for create. House level and block allocation are never raised | Raise house and room-type limits for the whole stay before posting; reset them after cut-over |
| 6 | `An active membership for type ONYXRWD exists` / `Membership Level must be specified` on profile PUT | 108 / 33 | The memberships post-phase re-posts memberships that the create already made. Level is empty when the V5 level is missing | Send the membership once (or merge by membershipId); default the level |
| 7 | `CRM11012 Invalid Preference Type Combination` (500 on profile POST), `Not found preference in cloud! Code NS…` (validation) | 101 + about 190 | The same preference code (NS, EXB, ADJ, S…) exists in several cloud groups (SMOKING + SPECIALS, ROOM FEATURES + SPECIALS). The V5 type SPE then points to the wrong group | Map code → group explicitly; dedupe the cloud preference catalogue |
| 8 | HTTP 413 on profile search | 44 | Group names containing `*` and `/` ("Goldenbell / HK\*180") were not escaped in the query string | URL-encode the value and strip wildcards |
| 9 | Field rejections: `Invalid value of: givenName` (78), surname (2), Alternate Name over 40 characters (2), Invalid Email (3), child age outside buckets (26), Rate Code NORATE invalid (2), company info missing (4) | 117 | Data quality in V5 (blank or odd names, CJK alt names, ages over 15) and NORATE missing in the cloud | Pre-clean in validation; create NORATE; widen ChildBuckets |
| 10 | `This Profile/reservation is being changed by another user`, generic 500 OPERAWS-ODE09997, `A task was canceled` | 6 + 53 + 3 | Cloud-side locks and timeouts | Retry with backoff (Polly is present but evidently not applied to these calls) |
| 11 | Token: `Unsupported Enterprise ID`, `Unsupported Client ID for enterprise onyxsg`, `Failed to authenticate application`, 404 HTML | 34 | Wrong enterprise or client during UAT and PROD setup | Validate the connection on screen 1 before going on |
| 12 | `HotelPreferencesGroupMapping.json contains errors!`, `Data at the root level is invalid` | 2 + 2 | A hand-edited mapping JSON and an empty or BOM-damaged XML file | Validate JSON on save; skip and report bad files |

**Wasted calls.** About 22% of all traffic (28,100 of 128,500 calls) did nothing useful. The preference catalogue was re-read 12,028 times when once per run is enough. 11,181 preference POSTs had an empty body. 4,918 block lookups repeated known misses. Every profile is created and then immediately read and PUT in full again. Removing them, plus the create-then-PUT round trip, would cut the calls per profile from about 8 to about 3.

**Where to look when something fails.** `MigrationErrors.txt` holds the post-phase errors per phase. `ValidationError/*.txt` holds conversion errors per file. In SQLite, run `SELECT * FROM HttpRequest WHERE HttpResponseCode >= 400` for the exact request and response. The `Reservation` and `Profile` rows with `CreateStatus = 'Failed'` or `UpdateStatus = 'Failed'` are the 68 records that still need attention (40 profiles, 28 reservations).

## Security and data-handling findings

The migration folder holds full card numbers and guest PII in clear text in three places, and the production OHIP credentials are written into every log. Treat the folder as PCI-scope data: restrict it, then purge or encrypt it after go-live. The values are deliberately not reproduced in this report.

| Finding | Where | Scale | Action |
| --- | --- | --- | --- |
| Full 15/16-digit PANs with expiry and holder name | OXI XML `creditCardNumber`; SQLite `RawFile.Content` and `HttpRequest.Request` | about 13,000 card elements in 800 sampled XMLs; 5,320 logged requests | Tokenise or mask before staging; purge `data.db` and the backups after go-live; never log request bodies with cards |
| The same PANs in plain-text NLog files | `logs/*.log` ("CREATE/UPDATE RESERVATION =====>" bodies) | 613 occurrences in one 9 MB log | Mask card fields in the logger; purge the logs |
| OHIP ClientId, encrypted client secret, password and app key printed at the start of every run | Each log ("General settings: {…}") and the error copies in `Error/config` | about 90 runs | Remove the settings dump; rotate the client secret and app key, because the decryption key is presumably inside the exe |
| Guest PII (names, emails, phones, addresses, ID and passport numbers, birth dates) in full | XML, `RawFile`, `HttpRequest`, logs, zipped copies under `XML/*.zip` | All 11,254 profiles | Retention and purge plan; encrypt at rest (the folder includes a SQLCipher browser, but `data.db` is not encrypted) |
| Several near-identical DB snapshots and zip archives | `data_*`, `XML/*.zip`, `HRS_Migration_Tool_41_AmariJB.zip` | 5 DB copies, about 70 MB of zips | Keep one controlled backup |

The licence check (`license.key`, "Incorrect license for current property!") ties the build to one property code. A rebuilt tool would need its own licensing approach if it is distributed.

## Rebuild blueprint

A duplicate tool needs seven modules and the same five-screen workflow. It should be built around three changes: a pre-flight check that blocks posting until the cloud setup is complete, an idempotent job store, and masking of card data at load time. With those in place, failure classes 1, 2, 3, 5 and 7 above are caught before any call is made.

**Stack.** Either keep .NET 8 (closest to the original, with NSwag clients generated from Oracle's OHIP OpenAPI specs), or use Node/TypeScript with a web UI, which matches your API-runner project and lets you reuse your Postman/OHIP collections for testing. The design below works for both.

| Module | Responsibility | Built from |
| --- | --- | --- |
| 1. Connection & auth | OAuth `client_credentials` with enterpriseId, token cache and refresh lock, headers `x-app-key` / `x-hotelid`, secrets in the OS keychain | Section "Processing pipeline", stage 1 |
| 2. Source reader | Parse `profile.fidelio.5.0` and `reservation.fidelio.5.0` XML into typed objects; read the `<?Label HOTEL\|TYPE\|id\|STATUS?>` header; mask PANs at load (keep last 4 + token) | Element inventories behind the two mapping tables |
| 3. Cloud catalogue | Load about 30 LOVs and config lists once per run into memory; preferences grouped by code | API catalogue, Config row |
| 4. Mapping engine | The same JSON format (cloud code → \[V5 codes\]) so existing files load unchanged; resolution: explicit → identity if in cloud → default → **error, never an empty string**; reject a V5 code mapped to two targets | Configuration and mapping files |
| 5. Transformers | Pure functions `OxiProfile → CrmProfile` and `OxiReservation → RsvReservation`, unit-tested against the stored XML/JSON pairs in `data.db` (11k profile and 1.9k reservation golden samples) | The two field-mapping tables |
| 6. Orchestrator | Job store (SQLite): entity, srcId, dstId, phase, status, attempt, last error code. Bounded worker pool, retry with backoff on 409/5xx/timeouts, resumable | Local SQLite database |
| 7. Validation & reports | Pre-flight report and post-run reconciliation: counts per status, the error-class table, a CSV of open items | Error analysis |

**Pre-flight checks (screen 4, before any POST).**

- [ ] Every rate, room type, market, source, guarantee, payment, package, transaction, commission and language code resolves to a non-empty cloud code
- [ ] Every `inventoryBlockCode` exists in the cloud (`GET /blk/v1/blocks?blockCode=`)
- [ ] Each preference code belongs to exactly one cloud group
- [ ] Child ages fit ChildBuckets; NORATE and FIX\_ME exist as rate codes
- [ ] Inventory: house and room-type availability is enough for every future night (from `inventoryStatistics`), otherwise raise sell limits for the full date range in one call
- [ ] Names, emails and alternate names pass OHIP length and format rules

**Improved call sequence per profile** (about 3 calls instead of about 9):

1. Search for a duplicate by name + email + type (URL-encoded, wildcards stripped).
2. `POST` the full profile with memberships, preferences and UDFs in the same body, or `PUT` the existing one. No create-then-update.
3. Only when needed: AR account, commission account, cashiering details.

**Improved call sequence per reservation:**

1. Resolve the guest, company, agent and group DstIds from the job store. Stop if any is missing.
2. `POST` the reservation including packages (`reservationPackages` is accepted on create), the block (`reservationBlock`) and UDFs.
3. Routing: one instruction per payee and folio window with billing codes only.
4. In-house reservations: assign the room, then check in.
5. Shares: combine after both legs exist.

**Build order.**

1. Auth, catalogue cache, source reader with PAN masking.
2. Mapping engine plus the mapping editor UI (reads the existing 44 files).
3. Profile transformer, tested on golden samples, then profile posting.
4. Reservation transformer and posting, then packages, routing and blocks.
5. Post-phases (shares, check-in), reconciliation report, then rates, packages and blocks as source entities if needed.

If you want, I can scaffold modules 1–5 next, starting with the transformer test harness built from the XML/JSON pairs in `data.db`.

## Limits and open questions

This is a behavioural model, not the source code. It is solid for what the logs and DB exercised (profiles and reservations at one property) and thin for features not used here.

- The DB stores CRM and RSV create calls under a truncated `EndPoint` (`/crm/v1/`, `/rsv/v1/`). The full paths come from the exe's string table and the response `links`.
- Rate-plan, package, block, AR-ledger, OOO/OOS and catering migration exist in the exe but have no data here. Their mappings are inferred from names only.
- The exact null field behind the 1,734 `toHotelReservationType` errors needs the code or a debugger. The CORPORATE/GROUP correlation is a lead, not proof.
- `DPLRI;201501` is an undocumented OPERA code. The duplicate/empty routing payload is the consistent pattern, but Oracle support would confirm the meaning.
- To verify: whether `reservationPackages` and `reservationBlock` are accepted on the create call for your OHIP version; check against your OpenAPI spec before relying on step 2 of the improved reservation sequence.
- Open question: were the 119 `FIX_ME` rate codes and the 136 packages folded into `TAX-IAN` intentional business decisions or placeholders?
- Open question: should travel-agent routing (RO/RB) be fixed and re-pushed for the in-house and future reservations it affected?
