# OHIP operations in scope

Generate clients only for these operations. Paths and methods come from the original tool's
traffic. Operation IDs marked (verify) must be confirmed against the OHIP OpenAPI spec files
before code generation. Put the spec files in docs/ohip-specs/ (CRM, RSV, BLK, INV, ARS, LOV,
config modules for your OPERA Cloud version).

## Auth
| Method | Path | Notes |
| --- | --- | --- |
| POST | /oauth/v1/tokens | grant_type=client_credentials, scope `urn:opc:hgbu:ws:__myscopes__`, enterpriseId required; headers x-app-key |

## Core (posting)
| Module | Method | Path | Operation ID | Used for |
| --- | --- | --- | --- | --- |
| CRM | GET | /crm/v1/profiles | getProfiles (verify) | Duplicate search: profileName, givenName, communication, profileType, hotelId, limit=1. URL-encode values |
| CRM | POST | /crm/v1/profiles | postProfile (verify) | Create profile (guest, company, agent, group) with memberships, preferences, UDFs in one body |
| CRM | GET | /crm/v1/profiles/{profileId} | getProfile (verify) | Read before update (fetchInstructions) |
| CRM | PUT | /crm/v1/profiles/{profileId} | putProfile (verify) | Update existing profile |
| CRM | POST/PUT | /crm/v1/profiles/{profileId}/preferences | getPreferenceForProfile (seen) | Only when preferences were not sent on create |
| CRM | PUT | /crm/v1/profiles/{profileId}/cashieringDetails | changeProfileCashieringDetails (seen) | Profile routing codes |
| CRM | POST | /crm/v1/profiles/{profileId}/commissionAccount | (verify) | Travel-agent commission account |
| ARS | GET | /ars/v1/accounts?accountNo=&hotelId= | (verify) | AR account exists? |
| ARS | POST | /ars/v1/hotels/{hotelId}/accounts | (verify) | Create AR account (type DFT) |
| RSV | POST | /rsv/v1/hotels/{hotelId}/reservations | postReservation (verify) | Create reservation |
| RSV | GET | /rsv/v1/hotels/{hotelId}/reservations/{reservationId} | getReservation (verify) | Confirmation number, read before update |
| RSV | PUT | /rsv/v1/hotels/{hotelId}/reservations/{reservationId} | putReservation (verify) | Update: packages, block link, routing |
| BLK | GET | /blk/v1/blocks?blockCode= | (verify) | Find block by code (pre-flight) |
| BLK | GET | /blk/v1/hotels/{hotelId}/blocks/{blockId}/availability | (verify) | Block inventory |
| BLK | PUT | /blk/v1/hotels/{hotelId}/blocks/{blockId}/allocationRange | (verify) | Add rooms to a block |
| INV | GET | /inv/v1/hotels/{hotelId}/inventoryStatistics?reportCode=RoomsAvailabilitySummary | (verify) | Availability per room type and date |
| INV | PUT | /inv/v1/hotels/{hotelId}/sellLimits | changeSellLimitByDateRange (seen) | Raise sell limits before posting |

## Reference data (loaded once per run)
| Path |
| --- |
| GET /bof/v1/hotels/{hotelId}/businessDate |
| GET /crm/config/v1/hotels/{hotelId}/preferences |
| GET /crm/config/v1/profileRestrictionReasons |
| GET /rsv/config/v1/hotels/{hotelId}/alertCodes?fetchInactive= |
| GET /rsv/config/v1/depositpolicies, /rsv/config/v1/cancelpolicies |
| GET /rtp/v1/packages?hotelId=&limit= |
| GET /fof/config/v1/revenueBucketTypes?hotelIds= |
| GET /blk/config/v1/blockRateOverrideReasons, /blk/config/v1/blockStatusCodes/nextStatusCodes |
| GET /lov/v1/listOfValues/hotels/{hotelId}/ transactionCodes, resortRateClasses, rateCategories, ratePlans, reservationStatusesHotel, paymentTypes, paymentMethods, rooms?includeInactiveFlag=, roomTypes, invItemsClasses, itemCodes, transportTypesHotel, commissionCode |
| GET /lov/v1/listOfValues/hotels/{hotelId}/includeInactive/N/sourceGroups (use `N`, not `False`) |
| GET /lov/v1/listOfValues/ MarketCodes, SourceCodes, PhoneTypes, LanguageCodes, IdentificationTypes, MembershipTypes, MembershipLevels, Origins, BlockOwners, Departments, departments/Reservation/noteTypes |

## Request headers on every call
`Authorization: Bearer <token>`, `x-app-key: <app key>`, `x-hotelid: <hotel id>`, `Content-Type: application/json`.
