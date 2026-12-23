# OHIP operations in scope

Generate clients only for these operations. Paths and methods come from the original tool's
traffic; operation IDs were checked on 2026-10-08 against the Swagger 2.0 files in
docs/ohip-specs/property/v1/ (paths below include each file's `basePath`). `go/cmd/specconv`
reads the Spec and Operation ID columns of this file (comma-separated IDs allowed), keeps only
those operations and converts them to OpenAPI 3 before `oapi-codegen` runs (see
docs/decisions.md). It refuses to run if an ID is not found or a row is marked (verify).

## Auth
| Method | Path | Notes |
| --- | --- | --- |
| POST | /oauth/v1/tokens | grant_type=client_credentials, scope `urn:opc:hgbu:ws:__myscopes__`, enterpriseId required; headers x-app-key |

## Core (posting)
| Spec | Method | Path | Operation ID | Used for |
| --- | --- | --- | --- | --- |
| crm | GET | /crm/v1/profiles | getProfiles | Duplicate search: profileName, givenName, communication, profileType, hotelId, limit=1. URL-encode values. Phase 22a: the following pages are read (`offset`, 20 a page) while `hasMore`, up to 200 hits; more is an error. Phase 22b: `keyword` (the V5 profile ID) finds the profile carrying the V5 ID stamp first |
| crm | POST | /crm/v1/profiles | postProfile | Create guest profile with memberships, preferences, UDFs in one body |
| crm | POST | /crm/v1/companies | postCompanyProfile | Create company, agent or group profile (`companyDetails` body, as the original tool posted) |
| crm | GET | /crm/v1/profiles/{profileId} | getProfile | Read before update (fetchInstructions). Phase 22a: fetchInstructions HistoryReservation and FutureReservation count the stay history of cloud profiles that are equal in every identity field (the tie-break of the duplicate match) |
| crm | PUT | /crm/v1/profiles/{profileId} | putProfile | Update existing profile |
| crm | POST | /crm/v1/profiles/{profileId}/preferences | postPreference | Only when preferences were not sent on create |
| crm | DELETE | /crm/v1/profiles/{profileId}/hotels/{hotelId}/preferenceType/{preferenceType}/preferences/{preferenceCode} | deletePreference | Phase 59d: a hotel preference the newest V5 export no longer has is deleted before the missing ones are added. Oracle sample "delete Preference" (no body). Verified on UAT HRSSG 2026-12-07 (`docs/ohip-templates/deletePreference.jsonc`) |
| crm | DELETE | /crm/v1/profiles/{profileId}/preferenceType/{preferenceType}/preferences/{preferenceCode} | deleteGlobalPreference | Phase 59d: as deletePreference for a global preference (decisions.md 2026-12-06 (3b)). Oracle sample "delete Global Preference" (no body). Verified on UAT HRSSG 2026-12-07 (`docs/ohip-templates/deletePreference.jsonc`) |
| crm | PUT | /crm/v1/profiles/{profileId}/cashieringDetails | changeProfileCashieringDetails | Profile routing codes (phase 31a): ONE list entry for the hotel with every code in `routingInstructions.billingInstructions[].billingCode`, `autoPopulateRouting` false, `hotelId`. UAT HRSSG 2026-11-21: OPERA keeps one cashiering entry per hotel and the PUT replaces it; the original tool's shape (one entry per code, `Newsamples/Data/data.db`) kept only the last code |
| crm | GET | /crm/v1/profiles/{profileId}/cashieringDetails?fetchRoutingInstruction=true&fetchPaymentMethod=true&hotelIds= | getCashieringDetails | Profile routing codes (phase 31a): read before the PUT (the codes already there are sent back with the new ones) and after it (read-back) |
| crm | POST | /crm/v1/profiles/{profileId}/commissionAccount | postProfileCommissionAccount | Add the travel-agent commission account when the agent has none at the hotel (phase 17m; body `docs/ohip-templates/postProfileCommissionAccount.jsonc`, verified on UAT 2026-11-05) |
| crm | PUT | /crm/v1/profiles/{profileId}/commissionAccount | setProfileCommissionAccount | Not called since phase 62e (R-22: refused for accounts the tool added; a change is delete, then add). It changed the commission code only (phase 17m) |
| crm | DELETE | /crm/v1/profiles/{profileId}/commissionAccount?hotelId=&bankAccountId=&bankAccountIdType=&commissionCode=&validatePending= | deleteProfileCommissionAccount | Remove the agent's commission account when its bank account must change: the PUT does not change it, so delete, then POST (phase 17m, the user's request 2026-11-05). Verified on UAT 2026-11-05 with profileType and profileContext (`docs/ohip-templates/deleteProfileCommissionAccount.jsonc`) |
| crm | GET | /crm/v1/profiles/{profileId}/commissionAccount?hotelIds= | getProfileCommissionAccount | Read the commission account before and after the POST or PUT (`profileCommissionAccountInfoList`) |
| crm | GET | /crm/v1/profiles/{profileId}/relationships | getProfileRelationships | Profile relationships (phase 17s/17t): read the source profile's links before and after the post |
| crm | POST | /crm/v1/profiles/{sourceProfileId}/relationships/{targetProfileId} | postProfileRelationship | Profile relationship: one link between two cloud profiles (OPERA keeps both sides) |
| crm | POST | /crm/v1/stayRecord | postStayRecord | Stay history: one V5 Stay file as a stay record of its profile (phase 12) |
| crm | GET | /crm/v1/stayRecord/{stayRecordId} | getStayRecordDetail | Read a posted stay record back |
| crm | GET | /crm/v1/profileStatistics?reportType=ProfileStayRecords | getProfileStatistics | Duplicate check before a stay record is posted |
| crm | PUT | /crm/v1/profiles/{profileId}/membershipType/{membershipType}/membershipId/{membershipId} | changeMembership | Masking test profiles on UAT: a membership card number (putProfile refuses to change it, CRM00052) |
| ars | GET | /ars/v1/accounts?accountNo=&hotelId= | getAccounts | AR account exists?; AR ledger (16e): the account's ID, profile ID and name; `ar accounts` lists the hotel's accounts (read-only); UAT refuses `limit` above 20 (OPERAWS-ODE09998) |
| ars | POST | /ars/v1/hotels/{hotelId}/accounts | postAccount | Create AR account (type DFT) |
| ars | GET | /ars/v1/hotels/{hotelId}/accounts/{accountId} | getAccount | Update missing data, AR type and AR note (phase 44): the account's details and comments (fetchInstructions Account, Comments), read before and after the write |
| ars | PUT | /ars/v1/hotels/{hotelId}/accounts/{accountId} | putAccount | Update missing data, AR type (phase 44a): the account's type and credit limit; body as the user's working request (docs/ohip-templates/putAccount.jsonc), every other value as read. UAT HRSSG 2026-11-27: a type that is not an AR type of the hotel (CITY) is dropped without an error (2xx, the rest applied); only the read-back shows it |
| ars | DELETE | /ars/v1/hotels/{hotelId}/accounts/{accountId} | deleteAccount | Phase 59d (decision Q4, decisions.md 2026-12-06): an AR number changed in V5 deletes the old account before the new one is created; a refused delete still creates the new one, with a warning naming the old account. Spec only, no sample. Verified on UAT HRSSG 2026-12-07: an account without a balance deleted; one with an open balance refused, HTTP 400 FOF00316 (`docs/ohip-templates/deleteAccount.jsonc`) |
| ars | POST | /ars/v1/hotels/{hotelId}/accounts/{accountId}/comments | postAccountComment | Update missing data, AR note (phase 44b): one AR_NOTES comment; body as the user's working request (docs/ohip-templates/postAccountComment.jsonc) |
| rsv | POST | /rsv/v1/hotels/{hotelId}/reservations | postReservation | Create reservation (cards as tokens) |
| rsv | GET | /rsv/v1/hotels/{hotelId}/reservations/{reservationId} | getReservation | Confirmation number, read before update; deposit ledger (16c): totalDepositPaid and currency (fetchInstructions TotalDepositPaid, RevenuesAndBalances) |
| rsv | GET | /rsv/v1/hotels/{hotelId}/reservations | getHotelReservations | Duplicate check: externalReferenceIds=<V5 id>, externalSystemCodes=PMSID; deposit ledger (16c): the reservation of a V5 RESV_NAME_ID not in the job store; guest ledger (16d): the same, or the reservation in house in a room (roomId, searchType InHouse); block shift (19f): the reservations of a block (`blockIds`, pages of 20 by `offset`) when `putBlockShift` is refused with BLK11043; records resolved by hand (23c, `resolve check`): `confirmationNumberList=<OPERA Cloud confirmation number>` with `resvExternalReferencesToFetch=PMSID`, tried read-only on UAT HRSSG 2026-11-14 (no working request existed): the answer has the shape of the arrival search, `reservations.reservationInfo[]` with `reservationIdList` (`type` Reservation = the reservation ID, `type` Confirmation = the number asked for), `roomStay.arrivalDate` / `departureDate`; reservation 26812770 gave ID 961191, the one the job store holds; an unknown number gives no reservation |
| rsv | PUT | /rsv/v1/hotels/{hotelId}/reservations/{reservationId} | putReservation | Update: packages, block link (routing has its own call, below) |
| rsv | POST | /rsv/v1/hotels/{hotelId}/reservations/linkedReservations/{reservationId} | postReservationLinks | Update missing data, Linked reservation (phase 24f): link a reservation to another one; body as Oracle's sample "post ReservationLinks" (docs/ohip-templates/postReservationLinks.jsonc); read back with getReservation fetchInstructions LinkedReservations |
| blk | POST | /blk/v1/hotels/{hotelId}/block | postBlock | Create a block from a V5 allotment (phase 8d), after `getBlocks` by code found none |
| blk | PUT | /blk/v1/hotels/{hotelId}/blocks/{blockId}/status | putBlockStatus | After `postBlock`: move the new block from its starting status (INQ) to the V5 status (e.g. DEF); checked on UAT 2026-10-20, a new block with DEF is refused (BLK01122). Phase 59g: a block in OPERA Cloud cancelled, lost or refused in V5 after the load goes to its mapped status (CXL, LOS, RGT) with `cancellationDetails` (V5 `cancelCode` and `cancelDescription`) and `cancelAllPMReservations: false`, as Oracle's sample "put Block Status DEF to CXL" |
| blk | PUT | /blk/v1/hotels/{hotelId}/blocks/{blockId}/allocation | putBlockAllocation | After `postBlock`, before the status change: the room grid (`INITIAL`, one entry per night with rooms and rates per room type); `postBlock` stores the header only (UAT 2026-10-20), the grid shape checked on UAT 2026-10-22. Block update (phase 59j): the grid of nights a longer block gains; past the start status a second call with `ACTUAL` for those nights (Oracle's "Open for Pickup", template `putBlockAllocation-actual.jsonc`), without which OPERA refuses pickup (BLK01054). Where OPERA refuses `INITIAL` past the start status (BLK00062, UAT 2026-12-22), `ACTUAL` with the rates alone opens the nights (phase 61c). `INITIAL` 0 rooms, or `ACTUAL` 0 rooms after BLK00062, on the nights a shorter block loses, before its `putBlock` timeSpan |
| blk | PUT | /blk/v1/hotels/{hotelId}/blocks/{blockId} | putBlock | Block update (phase 19e, `updateChangedRecords`): header fields only (`blockDetails`, `reservationDetails`) with `blockIdList`, as Oracle's "put Block (v1)" samples (partial change); profiles, owners and status are not sent. Block length (phase 59j): its own call with only `blockIdList`, `hotelId`, `markAsRecentlyAccessed` and `blockDetails` {`blockCode`, `timeSpan`} (template `putBlock-timeSpan.jsonc`; BLK01215 while a removed night holds rooms) |
| blk | PUT | /blk/v1/hotels/{hotelId}/blocks/{blockId}/shifts | putBlockShift | Block update (phase 19e): the V5 start date moved; shifts the block to `newStartDate` (same length), as Oracle's sample "put Block Shift Dates" |
| blk | GET | /blk/v1/hotels/{hotelId}/blocks/{blockId} | getBlock | Block update (phase 19e): the cloud block (dates, status, header) read before the update and read back after. Room grids with `roomAllocationCriteria`, 14 nights per call: `Actual` is the rooms in the block, compared with V5 and read back after `putBlockAllocation` (phase 61d); `Initial` stays 0 on nights opened with `ACTUAL` alone (61c); `Pickup` the rooms picked up |
| rtp | GET | /rtp/v1/hotels/{hotelId}/ratePlans/{ratePlanCode} | getRatePlan | Rate plan exists? (phase 13: found = matched, nothing sent); read-back after create |
| rtp | POST | /rtp/v1/hotels/{hotelId}/ratePlans | postRatePlan | Create a rate plan from a V5 rate header (phase 13) |
| rtp | GET | /rtp/v1/hotels/{hotelId}/ratePlans/{ratePlanCode}/schedules | getRatePlanSchedules | Read-back of a rate plan's schedules (`rate show`, phase 13c); read only |
| rtp | POST | /rtp/v1/hotels/{hotelId}/ratePlans/{ratePlanCode}/schedules | postRatePlanSchedules | After `postRatePlan`: one schedule per V5 rate detail (amounts `rate1`–`rate5`/`extraBed` and/or advanced daily base rate + offset, room types, packages, weekdays; phase 40a) |
| rtp | PUT | /rtp/v1/hotels/{hotelId}/ratePlans/{ratePlanCode} | putRatePlan | Rate update (phase 19d, `updateChangedRecords`): the whole V5 rate header, as Oracle's Postman sample "Update an existing Rate Plan" |
| rtp | PUT | /rtp/v1/hotels/{hotelId}/ratePlans/{ratePlanCode}/schedules | putRatePlanSchedules | Rate update (phase 19d): V5 details paired with the cloud schedules (same dates first, then by start order), each sent with its `ratePlanScheduleId` (`RateSetId`), as Oracle's sample "Update a Rate Plan Schedule", **without schedule packages** (UAT drops them, decisions.md 2026-11-03); extra V5 details go by `postRatePlanSchedules` |
| rtp | POST | /rtp/v1/hotels/{hotelId}/negotiatedRates | postNegotiatedRates | Profile negotiated rates (phase 17g): after rates, before reservations; one call per profile with one entry per rate plan (`ratePlanCode`, `negotiatedProfile[].profileIdList`, `rateInfoList[].newTimeSpan`), as Oracle's Postman sample "post Negotiated Rates" |
| rtp | GET | /rtp/v1/profiles/{profileId}/negotiatedRates | getNegotiatedRatesForGivenProfile | Duplicate check before `postNegotiatedRates` and read-back (phase 17g) |
| rtp | DELETE | /rtp/v1/hotels/{hotelId}/profiles/{profileId}/startDate/{startDate}/negotiatedRates/{ratePlanId} | deleteNegotiatedRates | Phase 59d: a negotiated rate the newest V5 export no longer has (or whose dates changed) is deleted before the missing ones are added. `ratePlanId` is the rate plan code (the read gives no other ID). Verified on UAT HRSSG 2026-12-07 (`docs/ohip-templates/deleteNegotiatedRates.jsonc`) |
| rtp | GET | /rtp/v1/hotels/{hotelId}/packages/{packageCode} | getPackage | Package exists? (phase 15: found = matched, nothing sent); read-back after create (`package show`) |
| rtp | POST | /rtp/v1/hotels/{hotelId}/packages/{packageCode} | postPackage | Create a package from a V5 package export (phase 15): header, posting rules and one schedule per V5 package detail in one body |
| rtp | PUT | /rtp/v1/hotels/{hotelId}/packages/{packageCode} | putPackage | Package update (phase 19e, `updateChangedRecords`): the create body with `adjustOverlappingRange` true, each V5 detail as `newTimeSpan` + prices, as Oracle's sample "put Package" |
| csh | PUT | /csh/v1/hotels/{hotelId}/reservations/{reservationId}/routingInstructions/create | putRoutingInstructions | Routing after create: one call per payee + folio window, with the guest in `guestInfo` and the weekday flags (checked on UAT: routing in the create body and rsv `postRoutingInstructions` answer success but store nothing). Existing routing is read with getReservation (fetchInstructions=RoutingInstructions) |
| csh | POST | /csh/v1/hotels/{hotelId}/reservations/{reservationId}/fixedCharges | postFixedCharges | Fixed charges after create (phase 17c): one call per V5 `ReservationFixedCharge`, `fixedCharges` as one object (schedule + charge), as Oracle's Postman sample sends it |
| csh | GET | /csh/v1/hotels/{hotelId}/reservations/{reservationId}/fixedCharges | getFixedCharges | Duplicate check before `postFixedCharges` and read-back (phase 17c). Send `type=Reservation` (and `idContext=OPERA`): without it UAT answers "Reservation Id was not found" (OPERAWS-RSV00060), checked 2026-10-26 |
| par | POST | /par/v1/hotels/{hotelId}/restrictions | postRestriction | Hotel-level restriction from the V5 RAVR replay (phase 14): one closing per key and date range, rate codes and room types or classes, weekdays. Never `clearAllRestrictions` or `deleteRestriction` |
| par | GET | /par/v1/hotels/{hotelId}/restrictions | getRestrictionsByDateRange | Duplicate check before `postRestriction` and read-back (phase 14) |
| blk | POST | /blk/v1/blocks/{blockId}/restrictions | postBlockRestriction | Block restriction from the V5 RAVR replay (phase 14), after the block is posted. Never `putClearAllRestrictions` or `deleteBlockRestriction` |
| blk | GET | /blk/v1/blocks/{blockId}/restrictions | getBlockRestrictions | Duplicate check before `postBlockRestriction` and read-back (phase 14) |

## Pre-flight (read only)
| Spec | Method | Path | Operation ID | Used for |
| --- | --- | --- | --- | --- |
| blk | GET | /blk/v1/blocks?blockCode= | getBlocks | Find block by code; also the duplicate check before `postBlock` and the block link in posting |
| blk | GET | /blk/v1/hotels/{hotelId}/blocks/{blockId}/availability | getBlockAvailability | The rooms left in a block (rooms minus pickup). Not called since phase 61d (the grid is read with `getBlock`); kept in the list of read operations |
| inv | GET | /inv/v1/hotels/{hotelId}/inventoryStatistics?reportCode=RoomsAvailabilitySummary | getInventoryStatistics | Availability per room type and date; also checked before each block grid |
| inv | GET | /inv/v1/hotels/{hotelId}/itemInventory | getItemInventory | Inventory items (extra bed, crib): with `sellInReservation=true` the items sellable on reservations, their codes (the catalogue list `itemCodes`; `getItemCodesLOV` gives item IDs, which postReservation does not take) and `total`/`available` per day; checked under a run-wide lock just before the create: a reservation whose item is short waits on `item:<code>` and is not posted (decisions.md 2026-10-26). Without `sellInReservation=true` UAT returns no items |

Not called (decided out of scope): `PUT /inv/v1/hotels/{hotelId}/sellLimits` and
`PUT /blk/v1/hotels/{hotelId}/blocks/{blockId}/allocationRange`.

## Optional post-phases (each behind a settings flag, default off)
| Spec | Method | Path | Operation ID | Flag |
| --- | --- | --- | --- | --- |
| fof | POST | /fof/v1/hotels/{hotelId}/reservations/{reservationId}/roomAssignments | postRoomAssignment | `checkIn` |
| fof | POST | /fof/v1/hotels/{hotelId}/reservations/{reservationId}/checkIns | postCheckIn | `checkIn` |
| rsv | POST | /rsv/v1/hotels/{hotelId}/reservations/{reservationId}/shares | postCombineShareReservations | `combineShares` |
| rsv | DELETE | /rsv/v1/hotels/{hotelId}/reservations/{reservationId}/shares | deleteShareReservation | `combineShares` + `updateChangedRecords`: break the share of a reservation whose V5 share partner changed (phase 19c), before the new combine |
| rsv | POST | /rsv/v1/hotels/{hotelId}/reservations/{reservationId}/cancellations | postCancelReservation | `cancellationSync` |
| rsv | PUT | /rsv/v1/hotels/{hotelId}/reservations/{reservationId}/cancellations | putReinstateReservation | `cancellationSync`: reinstate a reservation the tool cancelled whose newest V5 message is active again (phase 59f) |

## Utilities (CSV exports, docs/utilities-design.md)
| Spec | Method | Path | Operation ID | Used for |
| --- | --- | --- | --- | --- |
| hsk | GET | /hsk/v1/hotels/{hotelId}/housekeepingOverview | getHousekeepingOverview | Room status: read each room's housekeeping status first and read it back (phase 16a) |
| hsk | PUT | /hsk/v1/hotels/{hotelId}/rooms/status | putRoomRelatedStatus | Room status: set the housekeeping status of a list of rooms, one call per status (phase 16a) |
| hsk | GET | /hsk/v1/hotels/{hotelId}/rooms/outOfOrderRooms | getOutOfOrderRooms | OOO/OOS: read the out-of-order ranges first and read them back; startDate required, at most 90 days per call (phase 16b) |
| hsk | GET | /hsk/v1/hotels/{hotelId}/rooms/outOfServiceRooms | getOutOfServiceRooms | OOO/OOS: the same for out-of-service ranges (phase 16b) |
| hsk | POST | /hsk/v1/hotels/{hotelId}/rooms/outOfOrderRooms | postOutOfOrderRooms | OOO/OOS: set rooms out of order for a date range (reason, return status, remarks), one call per group (phase 16b) |
| hsk | POST | /hsk/v1/hotels/{hotelId}/rooms/outOfServiceRooms | postOutOfServiceRooms | OOO/OOS: the same for out of service (phase 16b) |
| csh | POST | /csh/v1/hotels/{hotelId}/reservations/{reservationId}/depositPayments | postDepositPayment | Deposit ledger: the deposit paid in V5 on a migrated reservation, one per V5 reservation (phase 16c) |
| csh | POST | /csh/v1/hotels/{hotelId}/reservations/{reservationId}/charges | postBillingCharges | Guest ledger: a positive V5 window balance as one charge on its folio window (phase 16d) |
| csh | POST | /csh/v1/hotels/{hotelId}/reservations/{reservationId}/payments | postBillingPayment | Guest ledger: a negative V5 window balance as one payment (credit) on its folio window (phase 16d) |
| csh | GET | /csh/v1/hotels/{hotelId}/transactions | getGuestsTransactions | Guest ledger: the reservation's postings, to find a MIG-GL reference first and read it back (phase 16d) |
| ars | POST | /ars/v1/oldBalances | postAROldBalances | AR ledger: a V5 open invoice as an AR old balance on its account, the hotel's template (phase 16e) |
| ars | GET | /ars/v1/invoicePayments/accounts/{accountId} | getInvoicesPayments | AR ledger: every invoice of the account (pages of 50, zero balances included), to find a MIG-AR old balance first and read it back (phase 16e). UAT stores an old balance's reference as `[Folio No. :<folioNo>] <reference> `, so the `reference` filter (exact match) never finds it: read unfiltered, strip the prefix and spaces |

## Reference data (loaded once per run)
| Spec | Path | Operation ID |
| --- | --- | --- |
| bof | GET /bof/v1/hotels/{hotelId}/businessDate | getBusinessDate |
| crmcfg | GET /crm/config/v1/hotels/{hotelId}/preferences | getPreferences |
| crmcfg | GET /crm/config/v1/preferences (template preferences: each code's `global` flag, which the hotel list lacks; sent as the profile preference's `global`) | getTemplatePreferences |
| crmcfg | GET /crm/config/v1/profileRestrictionReasons | getProfileRestrictionReasons |
| crmcfg | GET /crm/config/v1/keywordTypes | getKeywordTypes |
| crmcfg | GET /crm/config/v1/relationships (no filter: the pairs fromType/fromCode ↔ toType/toCode; types COMPANY, TRAVEL_AGENT, S = source, D = individual) | getProfileRelationships |
| rsvcfg | GET /rsv/config/v1/hotels/{hotelId}/alertCodes?fetchInactive= | getAlertCodes |
| rsvcfg | GET /rsv/config/v1/depositpolicies, /rsv/config/v1/cancelpolicies | getDepositPolicy, getCancellationPolicy |
| rtp | GET /rtp/v1/packages?hotelId=&limit= | getPackages |
| rtp | GET /rtp/v1/hotels/{hotelId}/packageForecastGroups | getHotelPackageForecastGroups |
| fofcfg | GET /fof/config/v1/revenueBucketTypes?hotelIds= | getRevenueBucketTypes |
| fofcfg | GET /fof/config/v1/revenueBucketCodes?hotelIds= (bucket type PROFILE kept) | getRevenueBucketCodes |
| fofcfg | GET /fof/config/v1/cashierDetails/cashiers?includeInactive=false (hotel from `x-hotelid`; every cashier, interface cashiers not attached to a user included, which `getListOfValues Cashiers` leaves out; the Migration postings cashier check, decisions.md 2026-11-30) | getCashiers |
| blkcfg | GET /blk/config/v1/blockRateOverrideReasons, /blk/config/v1/blockStatusCodes/nextStatusCodes, /blk/config/v1/blockCancellationReasons (phase 59g: the reason of a block cancelled, lost or refused in V5, V5 `cancelCode`) | getBlockRateOverrideReasons, getNextBlockStatusCodes, getBlockCancellationReasons |
| lov | GET /lov/v1/listOfValues/hotels/{hotelId}/transactionCodes | getTransactionCodesLOV |
| lov | GET /lov/v1/listOfValues/hotels/{hotelId}/resortRateClasses | getResortRateClassesLOV |
| lov | GET /lov/v1/listOfValues/hotels/{hotelId}/rateCategories | getRateCategoriesLOV |
| lov | GET /lov/v1/listOfValues/hotels/{hotelId}/ratePlans (only the rates on sale on the business date) | getRatePlansLOV |
| rtp | GET /rtp/v1/ratePlans?hotelId=&includeInactive=true&limit=100&offset= (phase 61a: every rate with its sell dates; the ones getRatePlansLOV leaves out are the list `ratePlansNotOnSale`. Without `includeInactive=true` it returns only the rates on sale. Paging: `hasMore`, `totalResults` and the next `offset` in `ratePlanShortInfoList`; an offset past the end repeats the last page; UAT HRSSG 2026-12-22: 97 rates, 76 on sale) | getRatePlans |
| lov | GET /lov/v1/listOfValues/hotels/{hotelId}/reservationStatusesHotel | getReservationStatusesHotelLOV |
| lov | GET /lov/v1/listOfValues/hotels/{hotelId}/paymentTypes | getPaymentTypesLOV |
| lov | GET /lov/v1/listOfValues/hotels/{hotelId}/paymentMethods | getPaymentMethodsLOV |
| lov | GET /lov/v1/listOfValues/hotels/{hotelId}/rooms?includeInactiveFlag= | getRoomsLOV |
| lov | GET /lov/v1/listOfValues/hotels/{hotelId}/roomTypes | getRoomTypesLOV |
| lov | GET /lov/v1/listOfValues/hotels/{hotelId}/invItemsClasses | getInvItemsClassesLOV |
| lov | GET /lov/v1/listOfValues/hotels/{hotelId}/itemCodes | getItemCodesLOV |
| lov | GET /lov/v1/listOfValues/hotels/{hotelId}/transportTypesHotel | getTransportTypesHotelLOV |
| lov | GET /lov/v1/listOfValues/hotels/{hotelId}/commissionCode | getCommissionCodeLOV |
| lov | GET /lov/v1/listOfValues/hotels/{hotelId}/bankAccounts (code = bank account ID; flexfields BankName, AccountNo, Currency) | getBankAccountsLOV |
| lov | GET /lov/v1/listOfValues/hotels/{hotelId}/arAccountTypes | getARAccountTypesLOV |
| lov | GET /lov/v1/listOfValues/hotels/{hotelId}/includeInactive/N/sourceGroups (spec allows `Y`/`N` only; use `N`, not `False`) | getSourceGroupsLOV |
| lov | GET /lov/v1/listOfValues/{name} with name = MarketCodes, SourceCodes, PhoneTypes, LanguageCodes, IdentificationTypes, MembershipTypes, MembershipLevels, Origins, BlockOwners, Departments, AddressTypes, GuaranteeCodes, VIPStatuses, CommunicationTypeEmail, CancellationReasons, Cashiers (the ledger utilities and `settings check`; IDs as codes) (all in the spec's `name` enum); MembershipLevels is also read per membership type with `parameterName=MembershipType&parameterValue=<type>`; Departments is read only with `parameterName=HotelCode&parameterValue=<hotel ID>` (without it OPERA Cloud answers another property's departments, decisions.md 2026-11-29) | getListOfValues |
| lov | GET /lov/v1/listOfValues/departments/RESERVATION/noteTypes (upper case: `Reservation`, as the original tool sent it, returns an empty list on UAT) | getNoteTypesLOV |
| entcfg | GET /ent/config/v1/settings?hotelId=&parameterNameWildCard= (OPERA Controls; read-only; the child buckets for `settings check` and the Connection screen, phase 26a) | getOperaSettings |

## S&C / OSEM (phase 60, read only)
Phase 60a (docs/osem-migration-study.md): read operations only, for `osem check` and later
read-back. Write operations (`postEvents`, `changeEventsResources`, …) are added in their own
phase, each after a working request (CLAUDE.md, ohip-template-first).
| Spec | Method | Path | Operation ID | Used for |
| --- | --- | --- | --- | --- |
| evm | GET | /evm/v1/hotels/{hotelId}/events/{eventId} | getEvent | Read one event (read-back) |
| evm | GET | /evm/v1/hotels/{hotelId}/events | getEventsOneHotel | Search the hotel's events (by block, dates, status) |
| evm | GET | /evm/v1/hotels/{hotelId}/eventsResources | getEventsResources | Read the menus and items booked on events (read-back) |
| evmcfg | GET | /evm/config/v1/cateringEventTypes | getFunctionSpaceEventTypes | Event types (`osem check` count; later mapping target) |
| evmcfg | GET | /evm/config/v1/hotels/{hotelId}/functionSpaces | getFunctionSpaces | Function spaces (`limit` at most 100 on UAT; menu classes, menu item classes and catering packages at most 25) |
| evmcfg | GET | /evm/config/v1/hotels/{hotelId}/functionSpaces/{functionSpaceCode}/configurations | getFunctionSpaceConfig | A function space's valid rental and setup codes |
| evmcfg | GET | /evm/config/v1/functionspaceSetupStyles | getFunctionSpaceSetupStyles | Setup styles |
| evmcfg | GET | /evm/config/v1/functionSpaceRentalCodes | getCateringRentalCodes | Rental codes |
| evmcfg | GET | /evm/config/v1/revenueTypes | getRevenueTypes | Catering revenue types |
| evmcfg | GET | /evm/config/v1/revenueGroups | getRevenueGroups | Catering revenue groups |
| evmcfg | GET | /evm/config/v1/itemClasses | getItemClasses | Item classes. Sent without `hotelId`: with it HRSSG-UAT returns an empty list (2026-12-12); the answer's entries carry their `hotelId`, and only the run's hotel is counted |
| evmcfg | GET | /evm/config/v1/hotels/{hotelId}/inventoryItems | getInventoryItems | Inventory items of the hotel |
| evmcfg | GET | /evm/config/v1/hotels/{hotelId}/cateringMenuClasses | getCateringMenuClasses | Menu classes |
| evmcfg | GET | /evm/config/v1/hotels/{hotelId}/cateringMenuItemClasses | getCateringMenuItemClasses | Menu item classes |
| evmcfg | GET | /evm/config/v1/hotels/{hotelId}/cateringMenuItems | getCateringMenuItems | Menu items |
| evmcfg | GET | /evm/config/v1/hotels/{hotelId}/cateringMenus | getCateringMenus | Menus |
| evmcfg | GET | /evm/config/v1/hotels/{hotelId}/cateringPackages | getCateringPackages | Catering packages |

## Request headers on every call
`Authorization: Bearer <token>`, `x-app-key: <app key>`, `x-hotelid: <hotel id>`, `Content-Type: application/json`.
