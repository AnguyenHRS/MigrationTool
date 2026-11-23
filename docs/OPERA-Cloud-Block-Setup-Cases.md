# OPERA Cloud block setup: cases, endpoints and bodies

All calls use `{{baseUrl}}` as host, a bearer token, and these headers: `x-app-key: {{appKey}}`, `x-hotelid: {{hotelId}}`, `externalData: false` (OPERA codes, no DVM). Values in `{{ }}` are Postman variables. The codes, dates and room types are placeholders (Oracle demo values), so replace them with your hotel's data.

Rules that apply to every case:
- `INITIAL` / `Initial` while the block is not open for pickup, `ACTUAL` / `Actual` once it is.
- If the control OCCUPANCY SPLIT PER ROOM TYPE is inactive, send inventory on `onePerson` only; if active, `onePerson` to `fourPerson`.
- If the header has a rate code, do not send rates in the grid (except the override case B2).
- Cell-by-cell grid calls need `start` = `end` on each element; range calls take one range per call.
- Cases marked TEST are not shown in Oracle's samples. Confirm them in your environment.

Case map:

| Case | What it is | API calls |
|---|---|---|
| A1 | Header, no rate code | `postBlock` |
| A2 / A2b | Header, one / several rate codes | `postBlock` |
| A3 | Catering only | `postBlock` |
| A4 | Inquiry / non-deduct header | `postBlock` |
| B1 | Rooms, rate code, no rate amounts | `postBlock` > `putBlockAllocation` or `putBlockAllocationRange` |
| B2 | Rooms, rate code, rate override | `postBlock` (override on) > `putBlockAllocation` |
| B3 | Rooms and rates, no rate code | `postBlock` > `putBlockAllocation` or `putBlockAllocationRange` |
| B4 | Rooms only, no rate code | `postBlock` > `putBlockAllocation` |
| B5 | Open for pickup | `putBlockStatusToOpen` > allocation with `ACTUAL` |
| C1-C4 | Pricing only | `putBlockAllocation`, `putBlockAllocationRange`, `putBlockRates` |


---

## A. Block header only (no allocation)

### A1 Header only - no rate code

Block header only, no rate code, no rooms. Possible only when the control RATE CODE MANDATORY BLOCK HEADER is inactive.

**Endpoint**

```
POST /blk/v1/hotels/{{hotelId}}/block
```

**Body**

```json
{
  "blocks": {
    "blockInfo": [
      {
        "block": {
          "blockDetails": {
            "blockCode": "{{blockCode}}",
            "blockName": "A1 header no rate {{blockCode}}",
            "blockAliases": [],
            "timeSpan": {
              "startDate": "{{blockStartDate}}",
              "endDate": "{{blockEndDate}}"
            },
            "shoulderDates": {},
            "blockStatus": {
              "bookingStatus": {
                "status": {
                  "code": "{{blockStatusCode}}"
                }
              }
            },
            "reservationType": {
              "reservationType": "{{deductResType}}"
            },
            "marketCode": {
              "marketCode": "{{marketCode}}"
            },
            "sourceOfSale": {
              "sourceCode": {
                "sourceCode": "{{sourceCode}}"
              }
            },
            "reservationMethod": {},
            "bookingType": {},
            "rateProtectionDetails": {
              "criteria": "None"
            },
            "nonCompeteDetails": {
              "criteria": "None"
            },
            "currencyCode": "{{currencyCode}}",
            "blockClassification": "RegularBooking",
            "cateringOnlyBlock": false,
            "allowRateOverride": false,
            "manualCutOff": false,
            "wholesaleBlock": false,
            "controlBlockLocally": false
          },
          "blockOwners": {
            "owner": [
              {
                "ownership": "Block",
                "ownerCode": "{{ownerCode}}",
                "primary": true
              },
              {
                "ownership": "Catering",
                "ownerCode": "{{ownerCode}}",
                "primary": true
              },
              {
                "ownership": "Rooms",
                "ownerCode": "{{ownerCode}}",
                "primary": true
              }
            ],
            "lockBlockOwners": false,
            "lockRoomsOwners": false,
            "lockCateringOwners": false
          },
          "reservationDetails": {
            "ratePlanCode": [],
            "traceCode": {},
            "breakfast": {
              "breakfastIncluded": false,
              "price": {
                "currencyCode": "{{currencyCode}}"
              }
            },
            "porterage": {
              "porterageIncluded": false,
              "price": {
                "currencyCode": "{{currencyCode}}"
              }
            },
            "elastic": 1,
            "suppressRate": false,
            "housing": true
          },
          "catering": {
            "cateringStatus": {
              "bookingStatus": {
                "status": {}
              }
            },
            "eventAttendees": {},
            "overrideEventsProcessingWarnings": true
          },
          "blockProfiles": {
            "fullOverlay": false
          },
          "blockPackages": [],
          "externalAttributes": {
            "eventType": "Convention",
            "rollEndDate": false
          },
          "hotelId": "{{hotelId}}",
          "markAsRecentlyAccessed": true
        }
      }
    ]
  }
}
```

### A2 Header only - with rate code

Block header only with one primary rate code. No rooms yet; rates will come from the rate code once rooms are loaded.

**Endpoint**

```
POST /blk/v1/hotels/{{hotelId}}/block
```

**Body**

```json
{
  "blocks": {
    "blockInfo": [
      {
        "block": {
          "blockDetails": {
            "blockCode": "{{blockCode}}",
            "blockName": "A2 header rate code {{blockCode}}",
            "blockAliases": [],
            "timeSpan": {
              "startDate": "{{blockStartDate}}",
              "endDate": "{{blockEndDate}}"
            },
            "shoulderDates": {},
            "blockStatus": {
              "bookingStatus": {
                "status": {
                  "code": "{{blockStatusCode}}"
                }
              }
            },
            "reservationType": {
              "reservationType": "{{deductResType}}"
            },
            "marketCode": {
              "marketCode": "{{marketCode}}"
            },
            "sourceOfSale": {
              "sourceCode": {
                "sourceCode": "{{sourceCode}}"
              }
            },
            "reservationMethod": {},
            "bookingType": {},
            "rateProtectionDetails": {
              "criteria": "None"
            },
            "nonCompeteDetails": {
              "criteria": "None"
            },
            "currencyCode": "{{currencyCode}}",
            "blockClassification": "RegularBooking",
            "cateringOnlyBlock": false,
            "allowRateOverride": false,
            "manualCutOff": false,
            "wholesaleBlock": false,
            "controlBlockLocally": false
          },
          "blockOwners": {
            "owner": [
              {
                "ownership": "Block",
                "ownerCode": "{{ownerCode}}",
                "primary": true
              },
              {
                "ownership": "Catering",
                "ownerCode": "{{ownerCode}}",
                "primary": true
              },
              {
                "ownership": "Rooms",
                "ownerCode": "{{ownerCode}}",
                "primary": true
              }
            ],
            "lockBlockOwners": false,
            "lockRoomsOwners": false,
            "lockCateringOwners": false
          },
          "reservationDetails": {
            "ratePlanCode": [
              {
                "primary": true,
                "ratePlanCode": "{{rateCode}}"
              }
            ],
            "traceCode": {},
            "breakfast": {
              "breakfastIncluded": false,
              "price": {
                "currencyCode": "{{currencyCode}}"
              }
            },
            "porterage": {
              "porterageIncluded": false,
              "price": {
                "currencyCode": "{{currencyCode}}"
              }
            },
            "elastic": 1,
            "suppressRate": false,
            "housing": true
          },
          "catering": {
            "cateringStatus": {
              "bookingStatus": {
                "status": {}
              }
            },
            "eventAttendees": {},
            "overrideEventsProcessingWarnings": true
          },
          "blockProfiles": {
            "fullOverlay": false
          },
          "blockPackages": [],
          "externalAttributes": {
            "eventType": "Convention",
            "rollEndDate": false
          },
          "hotelId": "{{hotelId}}",
          "markAsRecentlyAccessed": true
        }
      }
    ]
  }
}
```

### A2b Header only - multiple rate codes

Block header only with several rate codes (first one primary). Needs the control MULTI BLOCK RATES.

**Endpoint**

```
POST /blk/v1/hotels/{{hotelId}}/block
```

**Body**

```json
{
  "blocks": {
    "blockInfo": [
      {
        "block": {
          "blockDetails": {
            "blockCode": "{{blockCode}}",
            "blockName": "A2b header multi rate {{blockCode}}",
            "blockAliases": [],
            "timeSpan": {
              "startDate": "{{blockStartDate}}",
              "endDate": "{{blockEndDate}}"
            },
            "shoulderDates": {},
            "blockStatus": {
              "bookingStatus": {
                "status": {
                  "code": "{{blockStatusCode}}"
                }
              }
            },
            "reservationType": {
              "reservationType": "{{deductResType}}"
            },
            "marketCode": {
              "marketCode": "{{marketCode}}"
            },
            "sourceOfSale": {
              "sourceCode": {
                "sourceCode": "{{sourceCode}}"
              }
            },
            "reservationMethod": {},
            "bookingType": {},
            "rateProtectionDetails": {
              "criteria": "None"
            },
            "nonCompeteDetails": {
              "criteria": "None"
            },
            "currencyCode": "{{currencyCode}}",
            "blockClassification": "RegularBooking",
            "cateringOnlyBlock": false,
            "allowRateOverride": false,
            "manualCutOff": false,
            "wholesaleBlock": false,
            "controlBlockLocally": false
          },
          "blockOwners": {
            "owner": [
              {
                "ownership": "Block",
                "ownerCode": "{{ownerCode}}",
                "primary": true
              },
              {
                "ownership": "Catering",
                "ownerCode": "{{ownerCode}}",
                "primary": true
              },
              {
                "ownership": "Rooms",
                "ownerCode": "{{ownerCode}}",
                "primary": true
              }
            ],
            "lockBlockOwners": false,
            "lockRoomsOwners": false,
            "lockCateringOwners": false
          },
          "reservationDetails": {
            "ratePlanCode": [
              {
                "primary": true,
                "ratePlanCode": "{{rateCode}}"
              },
              {
                "primary": false,
                "ratePlanCode": "{{rateCode2}}"
              }
            ],
            "traceCode": {},
            "breakfast": {
              "breakfastIncluded": false,
              "price": {
                "currencyCode": "{{currencyCode}}"
              }
            },
            "porterage": {
              "porterageIncluded": false,
              "price": {
                "currencyCode": "{{currencyCode}}"
              }
            },
            "elastic": 1,
            "suppressRate": false,
            "housing": true
          },
          "catering": {
            "cateringStatus": {
              "bookingStatus": {
                "status": {}
              }
            },
            "eventAttendees": {},
            "overrideEventsProcessingWarnings": true
          },
          "blockProfiles": {
            "fullOverlay": false
          },
          "blockPackages": [],
          "externalAttributes": {
            "eventType": "Convention",
            "rollEndDate": false
          },
          "hotelId": "{{hotelId}}",
          "markAsRecentlyAccessed": true
        }
      }
    ]
  }
}
```

### A3 Header only - Catering Only (events, no rooms)

Catering-only block: events, no room allotment, no rate code. No grid calls afterwards.

**Endpoint**

```
POST /blk/v1/hotels/{{hotelId}}/block
```

**Body**

```json
{
  "blocks": {
    "blockInfo": [
      {
        "block": {
          "blockDetails": {
            "blockCode": "{{blockCode}}",
            "blockName": "A3 catering only {{blockCode}}",
            "blockAliases": [],
            "timeSpan": {
              "startDate": "{{blockStartDate}}",
              "endDate": "{{blockEndDate}}"
            },
            "shoulderDates": {},
            "blockStatus": {
              "bookingStatus": {
                "status": {
                  "code": "{{inquiryStatusCode}}"
                }
              }
            },
            "reservationType": {
              "reservationType": "{{nonDeductResType}}"
            },
            "marketCode": {
              "marketCode": "{{marketCode}}"
            },
            "sourceOfSale": {
              "sourceCode": {
                "sourceCode": "{{sourceCode}}"
              }
            },
            "reservationMethod": {},
            "bookingType": {},
            "rateProtectionDetails": {
              "criteria": "None"
            },
            "nonCompeteDetails": {
              "criteria": "None"
            },
            "currencyCode": "{{currencyCode}}",
            "blockClassification": "RegularBooking",
            "cateringOnlyBlock": true,
            "allowRateOverride": false,
            "manualCutOff": false,
            "wholesaleBlock": false,
            "controlBlockLocally": false
          },
          "blockOwners": {
            "owner": [
              {
                "ownership": "Block",
                "ownerCode": "{{ownerCode}}",
                "primary": true
              },
              {
                "ownership": "Catering",
                "ownerCode": "{{ownerCode}}",
                "primary": true
              },
              {
                "ownership": "Rooms",
                "ownerCode": "{{ownerCode}}",
                "primary": true
              }
            ],
            "lockBlockOwners": false,
            "lockRoomsOwners": false,
            "lockCateringOwners": false
          },
          "reservationDetails": {
            "ratePlanCode": [],
            "traceCode": {},
            "breakfast": {
              "breakfastIncluded": false,
              "price": {
                "currencyCode": "{{currencyCode}}"
              }
            },
            "porterage": {
              "porterageIncluded": false,
              "price": {
                "currencyCode": "{{currencyCode}}"
              }
            },
            "elastic": 1,
            "suppressRate": false,
            "housing": true
          },
          "catering": {
            "cateringStatus": {
              "bookingStatus": {
                "status": {
                  "code": "{{inquiryStatusCode}}"
                }
              }
            },
            "eventAttendees": {
              "noOfAttendees": 25,
              "attendeesGuaranteed": true
            },
            "overrideEventsProcessingWarnings": true
          },
          "blockProfiles": {
            "fullOverlay": false
          },
          "blockPackages": [],
          "externalAttributes": {
            "eventType": "Convention",
            "rollEndDate": false
          },
          "hotelId": "{{hotelId}}",
          "markAsRecentlyAccessed": true
        }
      }
    ]
  }
}
```

### A4 Header only - Inquiry / non-deduct

Header in an inquiry (non-deduct) status, so no inventory is deducted. Status and reservation type must be a non-deduct pair.

**Endpoint**

```
POST /blk/v1/hotels/{{hotelId}}/block
```

**Body**

```json
{
  "blocks": {
    "blockInfo": [
      {
        "block": {
          "blockDetails": {
            "blockCode": "{{blockCode}}",
            "blockName": "A4 inquiry non-deduct {{blockCode}}",
            "blockAliases": [],
            "timeSpan": {
              "startDate": "{{blockStartDate}}",
              "endDate": "{{blockEndDate}}"
            },
            "shoulderDates": {},
            "blockStatus": {
              "bookingStatus": {
                "status": {
                  "code": "{{inquiryStatusCode}}"
                }
              }
            },
            "reservationType": {
              "reservationType": "{{nonDeductResType}}"
            },
            "marketCode": {
              "marketCode": "{{marketCode}}"
            },
            "sourceOfSale": {
              "sourceCode": {
                "sourceCode": "{{sourceCode}}"
              }
            },
            "reservationMethod": {},
            "bookingType": {},
            "rateProtectionDetails": {
              "criteria": "None"
            },
            "nonCompeteDetails": {
              "criteria": "None"
            },
            "currencyCode": "{{currencyCode}}",
            "blockClassification": "RegularBooking",
            "cateringOnlyBlock": false,
            "allowRateOverride": false,
            "manualCutOff": false,
            "wholesaleBlock": false,
            "controlBlockLocally": false
          },
          "blockOwners": {
            "owner": [
              {
                "ownership": "Block",
                "ownerCode": "{{ownerCode}}",
                "primary": true
              },
              {
                "ownership": "Catering",
                "ownerCode": "{{ownerCode}}",
                "primary": true
              },
              {
                "ownership": "Rooms",
                "ownerCode": "{{ownerCode}}",
                "primary": true
              }
            ],
            "lockBlockOwners": false,
            "lockRoomsOwners": false,
            "lockCateringOwners": false
          },
          "reservationDetails": {
            "ratePlanCode": [
              {
                "primary": true,
                "ratePlanCode": "{{rateCode}}"
              }
            ],
            "traceCode": {},
            "breakfast": {
              "breakfastIncluded": false,
              "price": {
                "currencyCode": "{{currencyCode}}"
              }
            },
            "porterage": {
              "porterageIncluded": false,
              "price": {
                "currencyCode": "{{currencyCode}}"
              }
            },
            "elastic": 1,
            "suppressRate": false,
            "housing": true
          },
          "catering": {
            "cateringStatus": {
              "bookingStatus": {
                "status": {}
              }
            },
            "eventAttendees": {},
            "overrideEventsProcessingWarnings": true
          },
          "blockProfiles": {
            "fullOverlay": false
          },
          "blockPackages": [],
          "externalAttributes": {
            "eventType": "Convention",
            "rollEndDate": false
          },
          "hotelId": "{{hotelId}}",
          "markAsRecentlyAccessed": true
        }
      }
    ]
  }
}
```


---

## B. Block header + included allocation

### B1.1 Header with rate code (for allocation)

B1 = rooms with a rate code. Step 1: create the header with the rate code.

**Endpoint**

```
POST /blk/v1/hotels/{{hotelId}}/block
```

**Body**

Same body as A2 (only `blockName` differs).

### B1.2 Allocation, rate code - rooms only (cell by cell)

B1 step 2: load rooms per room type and date. No rates are sent; they populate from the header rate code. `INITIAL` while the block is not open for pickup.

**Endpoint**

```
PUT /blk/v1/hotels/{{hotelId}}/blocks/{{blockId}}/allocation
```

**Body**

```json
{
  "criteria": {
    "hotelId": "{{hotelId}}",
    "blockId": {
      "type": "Block",
      "idContext": "OPERA",
      "id": "{{blockId}}"
    },
    "allocationRoomTypes": [
      {
        "allocationGridDates": [
          {
            "roomAllocationInfo": [
              {
                "inventory": {
                  "forceOverbook": false,
                  "onePerson": 8
                },
                "rate": {},
                "start": "{{gridDate1}}",
                "end": "{{gridDate1}}"
              },
              {
                "inventory": {
                  "forceOverbook": false,
                  "onePerson": 6
                },
                "rate": {},
                "start": "{{gridDate2}}",
                "end": "{{gridDate2}}"
              }
            ],
            "allocation": "INITIAL"
          }
        ],
        "roomType": "{{roomType1}}"
      },
      {
        "allocationGridDates": [
          {
            "roomAllocationInfo": [
              {
                "inventory": {
                  "forceOverbook": false,
                  "onePerson": 3
                },
                "rate": {},
                "start": "{{gridDate1}}",
                "end": "{{gridDate1}}"
              },
              {
                "inventory": {
                  "forceOverbook": false,
                  "onePerson": 2
                },
                "rate": {},
                "start": "{{gridDate2}}",
                "end": "{{gridDate2}}"
              }
            ],
            "allocation": "INITIAL"
          }
        ],
        "roomType": "{{roomType2}}"
      }
    ],
    "genericRoomType": false
  }
}
```

### B1.3 Allocation, rate code - rooms only (range)

B1 step 2, range version: same rooms across a date range, one range per call.

**Endpoint**

```
PUT /blk/v1/hotels/{{hotelId}}/blocks/{{blockId}}/allocationRange
```

**Body**

```json
{
  "blockAllocationRange": {
    "blockId": {
      "type": "Block",
      "idContext": "OPERA",
      "id": "{{blockId}}"
    },
    "hotelId": "{{hotelId}}",
    "roomTypes": [
      "{{roomType1}}"
    ],
    "beginDate": "{{gridDate1}}",
    "endDate": "{{blockEndDate}}",
    "allocationType": "Initial",
    "incrementFlag": false,
    "blockInventory": {
      "onePerson": 8
    },
    "includedDays": "1111111",
    "rangeMode": "Core",
    "genericRoomType": false
  }
}
```

### B2.1 Header with rate code + allowRateOverride

B2 = rate code plus rate override. Step 1: header with rate code and `allowRateOverride=true` (needs ALLOW RATE EDITING WITH RATE CODE and the Override Rate Code Amounts task).

**Endpoint**

```
POST /blk/v1/hotels/{{hotelId}}/block
```

**Body**

```json
{
  "blocks": {
    "blockInfo": [
      {
        "block": {
          "blockDetails": {
            "blockCode": "{{blockCode}}",
            "blockName": "B2 rate override {{blockCode}}",
            "blockAliases": [],
            "timeSpan": {
              "startDate": "{{blockStartDate}}",
              "endDate": "{{blockEndDate}}"
            },
            "shoulderDates": {},
            "blockStatus": {
              "bookingStatus": {
                "status": {
                  "code": "{{blockStatusCode}}"
                }
              }
            },
            "reservationType": {
              "reservationType": "{{deductResType}}"
            },
            "marketCode": {
              "marketCode": "{{marketCode}}"
            },
            "sourceOfSale": {
              "sourceCode": {
                "sourceCode": "{{sourceCode}}"
              }
            },
            "reservationMethod": {},
            "bookingType": {},
            "rateProtectionDetails": {
              "criteria": "None"
            },
            "nonCompeteDetails": {
              "criteria": "None"
            },
            "currencyCode": "{{currencyCode}}",
            "blockClassification": "RegularBooking",
            "cateringOnlyBlock": false,
            "allowRateOverride": true,
            "manualCutOff": false,
            "wholesaleBlock": false,
            "controlBlockLocally": false
          },
          "blockOwners": {
            "owner": [
              {
                "ownership": "Block",
                "ownerCode": "{{ownerCode}}",
                "primary": true
              },
              {
                "ownership": "Catering",
                "ownerCode": "{{ownerCode}}",
                "primary": true
              },
              {
                "ownership": "Rooms",
                "ownerCode": "{{ownerCode}}",
                "primary": true
              }
            ],
            "lockBlockOwners": false,
            "lockRoomsOwners": false,
            "lockCateringOwners": false
          },
          "reservationDetails": {
            "ratePlanCode": [
              {
                "primary": true,
                "ratePlanCode": "{{rateCode}}"
              }
            ],
            "traceCode": {},
            "breakfast": {
              "breakfastIncluded": false,
              "price": {
                "currencyCode": "{{currencyCode}}"
              }
            },
            "porterage": {
              "porterageIncluded": false,
              "price": {
                "currencyCode": "{{currencyCode}}"
              }
            },
            "elastic": 1,
            "suppressRate": false,
            "housing": true
          },
          "catering": {
            "cateringStatus": {
              "bookingStatus": {
                "status": {}
              }
            },
            "eventAttendees": {},
            "overrideEventsProcessingWarnings": true
          },
          "blockProfiles": {
            "fullOverlay": false
          },
          "blockPackages": [],
          "externalAttributes": {
            "eventType": "Convention",
            "rollEndDate": false
          },
          "hotelId": "{{hotelId}}",
          "markAsRecentlyAccessed": true
        }
      }
    ]
  }
}
```

### B2.2 Allocation, rate code + overridden rates

B2 step 2: rooms plus a `RATES` group that overrides the rate-code amounts per date and room type.

**Endpoint**

```
PUT /blk/v1/hotels/{{hotelId}}/blocks/{{blockId}}/allocation
```

**Body**

```json
{
  "criteria": {
    "hotelId": "{{hotelId}}",
    "blockId": {
      "type": "Block",
      "idContext": "OPERA",
      "id": "{{blockId}}"
    },
    "allocationRoomTypes": [
      {
        "allocationGridDates": [
          {
            "roomAllocationInfo": [
              {
                "inventory": {
                  "forceOverbook": false
                },
                "rate": {
                  "onePerson": 220,
                  "twoPerson": 240
                },
                "start": "{{gridDate1}}",
                "end": "{{gridDate1}}"
              },
              {
                "inventory": {
                  "forceOverbook": false
                },
                "rate": {
                  "onePerson": 230,
                  "twoPerson": 250
                },
                "start": "{{gridDate2}}",
                "end": "{{gridDate2}}"
              }
            ],
            "allocation": "RATES"
          },
          {
            "roomAllocationInfo": [
              {
                "inventory": {
                  "forceOverbook": false,
                  "onePerson": 8
                },
                "rate": {},
                "start": "{{gridDate1}}",
                "end": "{{gridDate1}}"
              },
              {
                "inventory": {
                  "forceOverbook": false,
                  "onePerson": 6
                },
                "rate": {},
                "start": "{{gridDate2}}",
                "end": "{{gridDate2}}"
              }
            ],
            "allocation": "INITIAL"
          }
        ],
        "roomType": "{{roomType1}}"
      },
      {
        "allocationGridDates": [
          {
            "roomAllocationInfo": [
              {
                "inventory": {
                  "forceOverbook": false
                },
                "rate": {
                  "onePerson": 320,
                  "twoPerson": 370
                },
                "start": "{{gridDate1}}",
                "end": "{{gridDate1}}"
              },
              {
                "inventory": {
                  "forceOverbook": false
                },
                "rate": {
                  "onePerson": 330,
                  "twoPerson": 380
                },
                "start": "{{gridDate2}}",
                "end": "{{gridDate2}}"
              }
            ],
            "allocation": "RATES"
          },
          {
            "roomAllocationInfo": [
              {
                "inventory": {
                  "forceOverbook": false,
                  "onePerson": 3
                },
                "rate": {},
                "start": "{{gridDate1}}",
                "end": "{{gridDate1}}"
              },
              {
                "inventory": {
                  "forceOverbook": false,
                  "onePerson": 2
                },
                "rate": {},
                "start": "{{gridDate2}}",
                "end": "{{gridDate2}}"
              }
            ],
            "allocation": "INITIAL"
          }
        ],
        "roomType": "{{roomType2}}"
      }
    ],
    "genericRoomType": false
  }
}
```

### B2.3 Switch rate override on for an existing block

B2 alternative: switch override on for a block that was created with a rate code and `allowRateOverride=false`.

**Endpoint**

```
PUT /blk/v1/hotels/{{hotelId}}/blocks/{{blockId}}/rate/override
```

**Body**

```json
{
  "allowRateOverride": true,
  "hotelId": "{{hotelId}}",
  "blockIdList": [
    {
      "type": "Block",
      "idContext": "OPERA",
      "id": "{{blockId}}"
    }
  ],
  "rateOverrideReason": {
    "code": "{{rateOverrideReasonCode}}",
    "description": "Rate override"
  }
}
```

### B3.1 Header without rate code (for allocation)

B3 = rooms and rates, no rate code. Step 1: header without rate code.

**Endpoint**

```
POST /blk/v1/hotels/{{hotelId}}/block
```

**Body**

Same body as A1 (only `blockName` differs).

### B3.2 Allocation, no rate code - rooms and rates (cell by cell)

B3 step 2: rooms and rates typed into the grid (`RATES` + `INITIAL` groups).

**Endpoint**

```
PUT /blk/v1/hotels/{{hotelId}}/blocks/{{blockId}}/allocation
```

**Body**

Same body as B2.2.

### B3.3 Allocation, no rate code - rooms and rates (range)

B3 step 2, range version: `blockInventory` and `blockRates` together.

**Endpoint**

```
PUT /blk/v1/hotels/{{hotelId}}/blocks/{{blockId}}/allocationRange
```

**Body**

```json
{
  "blockAllocationRange": {
    "blockId": {
      "type": "Block",
      "idContext": "OPERA",
      "id": "{{blockId}}"
    },
    "hotelId": "{{hotelId}}",
    "roomTypes": [
      "{{roomType1}}"
    ],
    "beginDate": "{{gridDate1}}",
    "endDate": "{{blockEndDate}}",
    "allocationType": "Initial",
    "incrementFlag": false,
    "blockInventory": {
      "onePerson": 8
    },
    "blockRates": {
      "onePerson": 240,
      "twoPerson": 280
    },
    "includedDays": "1111111",
    "rangeMode": "Core",
    "genericRoomType": false
  }
}
```

### B4.1 Header without rate code (rooms only)

B4 = rooms only, no rate code, no rates. Step 1: header without rate code.

**Endpoint**

```
POST /blk/v1/hotels/{{hotelId}}/block
```

**Body**

Same body as A1 (only `blockName` differs).

### B4.2 Allocation, no rate code - rooms only, rates left empty

B4 step 2: `INITIAL` group only, `rate` left empty. Rates can be added later (see C cases).

**Endpoint**

```
PUT /blk/v1/hotels/{{hotelId}}/blocks/{{blockId}}/allocation
```

**Body**

Same body as B1.2.

### B5.1 Open block for pickup

B5 = block open for pickup. Opens the block; after this, inventory updates must use `ACTUAL`.

**Endpoint**

```
PUT /blk/v1/hotels/{{hotelId}}/blocks/{{blockId}}/openStatus
```

**Body**

```json
{
  "hotelId": "{{hotelId}}",
  "blockId": {
    "type": "Block",
    "idContext": "OPERA",
    "id": "{{blockId}}"
  }
}
```

### B5.2 Allocation, open for pickup (ACTUAL, cell by cell)

B5 step 2: change rooms (and optionally rates) after open for pickup, `allocation=ACTUAL`.

**Endpoint**

```
PUT /blk/v1/hotels/{{hotelId}}/blocks/{{blockId}}/allocation
```

**Body**

```json
{
  "criteria": {
    "hotelId": "{{hotelId}}",
    "blockId": {
      "type": "Block",
      "idContext": "OPERA",
      "id": "{{blockId}}"
    },
    "allocationRoomTypes": [
      {
        "allocationGridDates": [
          {
            "roomAllocationInfo": [
              {
                "inventory": {
                  "forceOverbook": false
                },
                "rate": {
                  "onePerson": 220,
                  "twoPerson": 240
                },
                "start": "{{gridDate1}}",
                "end": "{{gridDate1}}"
              },
              {
                "inventory": {
                  "forceOverbook": false
                },
                "rate": {
                  "onePerson": 230,
                  "twoPerson": 250
                },
                "start": "{{gridDate2}}",
                "end": "{{gridDate2}}"
              }
            ],
            "allocation": "RATES"
          },
          {
            "roomAllocationInfo": [
              {
                "inventory": {
                  "forceOverbook": false,
                  "onePerson": 8
                },
                "rate": {},
                "start": "{{gridDate1}}",
                "end": "{{gridDate1}}"
              },
              {
                "inventory": {
                  "forceOverbook": false,
                  "onePerson": 6
                },
                "rate": {},
                "start": "{{gridDate2}}",
                "end": "{{gridDate2}}"
              }
            ],
            "allocation": "ACTUAL"
          }
        ],
        "roomType": "{{roomType1}}"
      },
      {
        "allocationGridDates": [
          {
            "roomAllocationInfo": [
              {
                "inventory": {
                  "forceOverbook": false
                },
                "rate": {
                  "onePerson": 320,
                  "twoPerson": 370
                },
                "start": "{{gridDate1}}",
                "end": "{{gridDate1}}"
              },
              {
                "inventory": {
                  "forceOverbook": false
                },
                "rate": {
                  "onePerson": 330,
                  "twoPerson": 380
                },
                "start": "{{gridDate2}}",
                "end": "{{gridDate2}}"
              }
            ],
            "allocation": "RATES"
          },
          {
            "roomAllocationInfo": [
              {
                "inventory": {
                  "forceOverbook": false,
                  "onePerson": 3
                },
                "rate": {},
                "start": "{{gridDate1}}",
                "end": "{{gridDate1}}"
              },
              {
                "inventory": {
                  "forceOverbook": false,
                  "onePerson": 2
                },
                "rate": {},
                "start": "{{gridDate2}}",
                "end": "{{gridDate2}}"
              }
            ],
            "allocation": "ACTUAL"
          }
        ],
        "roomType": "{{roomType2}}"
      }
    ],
    "genericRoomType": false
  }
}
```

### B5.3 Allocation, open for pickup (ACTUAL, range)

B5 step 2, range version, `allocationType=Actual`.

**Endpoint**

```
PUT /blk/v1/hotels/{{hotelId}}/blocks/{{blockId}}/allocationRange
```

**Body**

```json
{
  "blockAllocationRange": {
    "blockId": {
      "type": "Block",
      "idContext": "OPERA",
      "id": "{{blockId}}"
    },
    "hotelId": "{{hotelId}}",
    "roomTypes": [
      "{{roomType1}}"
    ],
    "beginDate": "{{gridDate1}}",
    "endDate": "{{blockEndDate}}",
    "allocationType": "Actual",
    "incrementFlag": false,
    "blockInventory": {
      "onePerson": 8
    },
    "includedDays": "1111111",
    "rangeMode": "Core",
    "genericRoomType": false
  }
}
```


---

## C. Pricing only (rates with or without rooms)

### C0 Header without rate code (for pricing-only tests)

Header (no rate code) used for the pricing-only tests C1 and C2.

**Endpoint**

```
POST /blk/v1/hotels/{{hotelId}}/block
```

**Body**

Same body as A1 (only `blockName` differs).

### C1 Pricing only - RATES group, no inventory (cell by cell)

Pricing only: `RATES` groups with empty inventory, no rooms. TEST: Oracle shows this group only inside larger bodies.

**Endpoint**

```
PUT /blk/v1/hotels/{{hotelId}}/blocks/{{blockId}}/allocation
```

**Body**

```json
{
  "criteria": {
    "hotelId": "{{hotelId}}",
    "blockId": {
      "type": "Block",
      "idContext": "OPERA",
      "id": "{{blockId}}"
    },
    "allocationRoomTypes": [
      {
        "allocationGridDates": [
          {
            "roomAllocationInfo": [
              {
                "inventory": {
                  "forceOverbook": false
                },
                "rate": {
                  "onePerson": 220,
                  "twoPerson": 240
                },
                "start": "{{gridDate1}}",
                "end": "{{gridDate1}}"
              },
              {
                "inventory": {
                  "forceOverbook": false
                },
                "rate": {
                  "onePerson": 230,
                  "twoPerson": 250
                },
                "start": "{{gridDate2}}",
                "end": "{{gridDate2}}"
              }
            ],
            "allocation": "RATES"
          }
        ],
        "roomType": "{{roomType1}}"
      },
      {
        "allocationGridDates": [
          {
            "roomAllocationInfo": [
              {
                "inventory": {
                  "forceOverbook": false
                },
                "rate": {
                  "onePerson": 320,
                  "twoPerson": 370
                },
                "start": "{{gridDate1}}",
                "end": "{{gridDate1}}"
              },
              {
                "inventory": {
                  "forceOverbook": false
                },
                "rate": {
                  "onePerson": 330,
                  "twoPerson": 380
                },
                "start": "{{gridDate2}}",
                "end": "{{gridDate2}}"
              }
            ],
            "allocation": "RATES"
          }
        ],
        "roomType": "{{roomType2}}"
      }
    ],
    "genericRoomType": false
  }
}
```

### C2a Pricing only - range, Initial, blockRates only

Pricing only by range: `blockRates` without `blockInventory`. TEST.

**Endpoint**

```
PUT /blk/v1/hotels/{{hotelId}}/blocks/{{blockId}}/allocationRange
```

**Body**

```json
{
  "blockAllocationRange": {
    "blockId": {
      "type": "Block",
      "idContext": "OPERA",
      "id": "{{blockId}}"
    },
    "hotelId": "{{hotelId}}",
    "roomTypes": [
      "{{roomType1}}"
    ],
    "beginDate": "{{gridDate1}}",
    "endDate": "{{blockEndDate}}",
    "allocationType": "Initial",
    "incrementFlag": false,
    "blockRates": {
      "onePerson": 240,
      "twoPerson": 280
    },
    "includedDays": "1111111",
    "rangeMode": "Core",
    "genericRoomType": false
  }
}
```

### C2b Pricing only - range, allocationType Rates

Pricing only by range using `allocationType=Rates` (valid enum value). TEST.

**Endpoint**

```
PUT /blk/v1/hotels/{{hotelId}}/blocks/{{blockId}}/allocationRange
```

**Body**

```json
{
  "blockAllocationRange": {
    "blockId": {
      "type": "Block",
      "idContext": "OPERA",
      "id": "{{blockId}}"
    },
    "hotelId": "{{hotelId}}",
    "roomTypes": [
      "{{roomType1}}"
    ],
    "beginDate": "{{gridDate1}}",
    "endDate": "{{blockEndDate}}",
    "allocationType": "Rates",
    "incrementFlag": false,
    "blockRates": {
      "onePerson": 240,
      "twoPerson": 280
    },
    "includedDays": "1111111",
    "rangeMode": "Core",
    "genericRoomType": false
  }
}
```

### C3.1 Header with shoulder dates

Header with shoulder dates around the core stay, to price shoulder nights.

**Endpoint**

```
POST /blk/v1/hotels/{{hotelId}}/block
```

**Body**

```json
{
  "blocks": {
    "blockInfo": [
      {
        "block": {
          "blockDetails": {
            "blockCode": "{{blockCode}}",
            "blockName": "C3 shoulder {{blockCode}}",
            "blockAliases": [],
            "timeSpan": {
              "startDate": "{{blockStartDate}}",
              "endDate": "{{blockEndDate}}"
            },
            "shoulderDates": {
              "startDate": "{{shoulderStartDate}}",
              "endDate": "{{shoulderEndDate}}"
            },
            "blockStatus": {
              "bookingStatus": {
                "status": {
                  "code": "{{blockStatusCode}}"
                }
              }
            },
            "reservationType": {
              "reservationType": "{{deductResType}}"
            },
            "marketCode": {
              "marketCode": "{{marketCode}}"
            },
            "sourceOfSale": {
              "sourceCode": {
                "sourceCode": "{{sourceCode}}"
              }
            },
            "reservationMethod": {},
            "bookingType": {},
            "rateProtectionDetails": {
              "criteria": "None"
            },
            "nonCompeteDetails": {
              "criteria": "None"
            },
            "currencyCode": "{{currencyCode}}",
            "blockClassification": "RegularBooking",
            "cateringOnlyBlock": false,
            "allowRateOverride": false,
            "manualCutOff": false,
            "wholesaleBlock": false,
            "controlBlockLocally": false
          },
          "blockOwners": {
            "owner": [
              {
                "ownership": "Block",
                "ownerCode": "{{ownerCode}}",
                "primary": true
              },
              {
                "ownership": "Catering",
                "ownerCode": "{{ownerCode}}",
                "primary": true
              },
              {
                "ownership": "Rooms",
                "ownerCode": "{{ownerCode}}",
                "primary": true
              }
            ],
            "lockBlockOwners": false,
            "lockRoomsOwners": false,
            "lockCateringOwners": false
          },
          "reservationDetails": {
            "ratePlanCode": [],
            "traceCode": {},
            "breakfast": {
              "breakfastIncluded": false,
              "price": {
                "currencyCode": "{{currencyCode}}"
              }
            },
            "porterage": {
              "porterageIncluded": false,
              "price": {
                "currencyCode": "{{currencyCode}}"
              }
            },
            "elastic": 1,
            "suppressRate": false,
            "housing": true
          },
          "catering": {
            "cateringStatus": {
              "bookingStatus": {
                "status": {}
              }
            },
            "eventAttendees": {},
            "overrideEventsProcessingWarnings": true
          },
          "blockProfiles": {
            "fullOverlay": false
          },
          "blockPackages": [],
          "externalAttributes": {
            "eventType": "Convention",
            "rollEndDate": false
          },
          "hotelId": "{{hotelId}}",
          "markAsRecentlyAccessed": true
        }
      }
    ]
  }
}
```

### C3.2 Shoulder start - rates only

Rates on the start shoulder dates (`rangeMode=ShoulderStart`; use `ShoulderEnd` for the other side). No inventory on shoulder dates. TEST.

**Endpoint**

```
PUT /blk/v1/hotels/{{hotelId}}/blocks/{{blockId}}/allocationRange
```

**Body**

```json
{
  "blockAllocationRange": {
    "blockId": {
      "type": "Block",
      "idContext": "OPERA",
      "id": "{{blockId}}"
    },
    "hotelId": "{{hotelId}}",
    "roomTypes": [
      "{{roomType1}}"
    ],
    "beginDate": "{{shoulderStartDate}}",
    "endDate": "{{blockStartDate}}",
    "allocationType": "Initial",
    "incrementFlag": false,
    "blockRates": {
      "onePerson": 240,
      "twoPerson": 280
    },
    "includedDays": "1111111",
    "rangeMode": "ShoulderStart",
    "genericRoomType": false
  }
}
```

### C4 Refresh block rates from the rate code

Refresh block rates from the header rate code after the rate code's rates changed.

**Endpoint**

```
PUT /blk/v1/blocks/{{blockId}}/rates
```

**Body**

Same body as B5.1.


---

## D. Verify

### D1 Verify header

Read back the block header.

**Endpoint**

```
GET /blk/v1/hotels/{{hotelId}}/blocks/{{blockId}}?fetchInstructions=Block
```

**Body**

None.

### D2 Verify rate grid (rooms + rates)

Read back the Initial rooms and Rates grids.

**Endpoint**

```
GET /blk/v1/hotels/{{hotelId}}/blocks/{{blockId}}?fetchAllocatedRoomTypes=true&roomAllocationCriteria=Initial&roomAllocationCriteria=Rates&fetchInstructions=RateGrid&startDate={{blockStartDate}}&numberOfDays=3
```

**Body**

None.
