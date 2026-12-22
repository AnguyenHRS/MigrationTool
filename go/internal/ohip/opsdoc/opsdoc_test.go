package opsdoc

import (
	"os"
	"strings"
	"testing"
)

const sample = `# Ops

## Auth
| Method | Path | Notes |
| --- | --- | --- |
| POST | /oauth/v1/tokens | not read: no Spec column |

## Core
| Spec | Method | Path | Operation ID | Used for |
| --- | --- | --- | --- | --- |
| crm | GET | /crm/v1/profiles | getProfiles | search |
| crm | POST | /crm/v1/profiles | postProfile | create |

Text between tables.

| Spec | Path | Operation ID |
| --- | --- | --- |
| rsvcfg | GET /a, /b | getDepositPolicy, getCancellationPolicy |
`

func TestParse(t *testing.T) {
	ops, err := Parse(strings.NewReader(sample))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, op := range ops {
		got = append(got, op.Spec+"/"+op.ID)
	}
	want := "crm/getProfiles crm/postProfile rsvcfg/getDepositPolicy rsvcfg/getCancellationPolicy"
	if strings.Join(got, " ") != want {
		t.Errorf("got %v, want %s", got, want)
	}
	if !strings.Contains(ops[0].Row, "/crm/v1/profiles") || ops[0].Line != 11 {
		t.Errorf("row/line not kept: %+v", ops[0])
	}
}

func TestParseErrors(t *testing.T) {
	header := "| Spec | Path | Operation ID |\n| --- | --- | --- |\n"
	tests := []struct{ name, doc, wantErr string }{
		{"verify left", header + "| lov | GET /x | (verify) |\n", "(verify)"},
		{"verify after id", header + "| lov | GET /x | getX (verify) |\n", "(verify)"},
		{"empty id", header + "| lov | GET /x | getX, |\n", "invalid operation ID"},
		{"short row", header + "| lov |\n", "cells"},
		{"no tables", "# nothing\n", "no operation IDs"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse(strings.NewReader(tt.doc))
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("err = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestBySpecRejectsDuplicates(t *testing.T) {
	ops := []Op{{Spec: "crm", ID: "getProfile", Line: 3}, {Spec: "crm", ID: "getProfile", Line: 9}}
	if _, err := BySpec(ops); err == nil || !strings.Contains(err.Error(), "already listed on line 3") {
		t.Errorf("err = %v", err)
	}
}

// TestRealDoc pins the size of the operation list so an accidental table break is noticed.
func TestRealDoc(t *testing.T) {
	f, err := os.Open("../../../../docs/ohip-operations.md")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	ops, err := Parse(f)
	if err != nil {
		t.Fatal(err)
	}
	specs, err := BySpec(ops)
	if err != nil {
		t.Fatal(err)
	}
	// 46 since phase 4b added postCompanyProfile; 48 in 14 since 8b added getHotelReservations
	// and csh putRoutingInstructions; 51 since 8d added postBlock, putBlockStatus and putBlockAllocation;
	// 55 since 12 added postStayRecord, getStayRecordDetail, getProfileStatistics and
	// getRevenueBucketCodes; 56 with changeMembership (masking test profiles on UAT); 59 since 13a
	// added getRatePlan, postRatePlan and postRatePlanSchedules; 60 since 13c added getRatePlanSchedules;
	// 64 in 15 since 14 added par postRestriction, getRestrictionsByDateRange and blk
	// postBlockRestriction, getBlockRestrictions; 67 since 15 added getPackage, postPackage and
	// getHotelPackageForecastGroups; 69 in 16 since 16a added hsk getHousekeepingOverview and
	// putRoomRelatedStatus; 73 since 16b added getOutOfOrderRooms, getOutOfServiceRooms,
	// postOutOfOrderRooms and postOutOfServiceRooms; 74 since 16c added postDepositPayment; 77 since 16d added postBillingCharges,
	// postBillingPayment and getGuestsTransactions. 79 since 16e added postAROldBalances and getInvoicesPayments;
	// 81 since 17c added postFixedCharges and getFixedCharges; 82 since inv getItemInventory (item
	// codes and availability); 83 since 17e added crmcfg getKeywordTypes; 85 since 17g added rtp
	// postNegotiatedRates and getNegotiatedRatesForGivenProfile; 86 since 19c added rsv
	// deleteShareReservation; 88 since 19d added rtp putRatePlan and putRatePlanSchedules; 92
	// since 19e added blk putBlock, putBlockShift, getBlock and rtp putPackage; 95 since 17s
	// added crm getProfileRelationships, postProfileRelationship and crmcfg getProfileRelationships;
	// 99 since 17m added crm setProfileCommissionAccount, getProfileCommissionAccount,
	// deleteProfileCommissionAccount and lov
	// getBankAccountsLOV; 100 since 24f added rsv postReservationLinks; 101 in 17 specs since 26a
	// added entcfg getOperaSettings; 102 since 31a added crm getCashieringDetails; 103 since 35a
	// added crmcfg getTemplatePreferences; 106 since 44 added ars getAccount, putAccount and
	// postAccountComment; 107 since the cashier check (2026-11-30) added the fofcfg cashier list;
	// 111 since phase 59d added deleteAccount, deleteNegotiatedRates, deletePreference and
	// deleteGlobalPreference; 112 since phase 59f added putReinstateReservation; 113 since phase
	// 59g added getBlockCancellationReasons; 130 in 19 specs since phase 60a added the S&C read
	// operations of evm and evmcfg; 131 since phase 61a added rtp getRatePlans.
	if len(ops) != 131 || len(specs) != 19 {
		t.Errorf("got %d operations in %d specs, want 131 in 19", len(ops), len(specs))
	}
}
