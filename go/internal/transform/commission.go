package transform

import (
	"oxi2ohip/internal/catalogue"
)

// CommissionAccount is a travel agent's commission account at the hotel (phase 17m): the cloud
// commission code and the hotel's bank account (setting commissionBankAccount; V5 has none).
type CommissionAccount struct {
	Code        string
	BankAccount string
}

// commissionAccount picks the commission account from the resolved commissions. OPERA Cloud
// keeps one account per hotel, so a second, different code is left out with a warning. Without
// the bank account setting, or with one the hotel does not have, nothing is sent (warning) and the
// profile is still posted, as for an unmapped commission code (decisions.md 2026-10-09).
func (b *builder) commissionAccount(in []CommissionInfo, opt ProfileOptions) *CommissionAccount {
	if len(in) == 0 {
		return nil
	}
	const field = "ResortCommissions/ResortCommission"
	code := in[0].CommissionCode
	for _, c := range in[1:] {
		if c.CommissionCode != code {
			b.ps.add(SeverityWarning, field, c.CommissionCode, "a second commission code: only "+code+" is sent (one commission account per hotel)")
		}
	}
	bank := trim(opt.CommissionBankAccount)
	if bank == "" {
		b.ps.add(SeverityWarning, field, code, "commission account not sent: setting commissionBankAccount is empty")
		return nil
	}
	if cat := b.res.Catalogue; cat != nil && cat.Len(catalogue.ListBankAccounts) > 0 && !cat.Has(catalogue.ListBankAccounts, bank) {
		b.ps.add(SeverityWarning, field, code, "commission account not sent: bank account "+bank+" (setting commissionBankAccount) is not one of the hotel's bank accounts")
		return nil
	}
	return &CommissionAccount{Code: code, BankAccount: bank}
}

// CommissionAccountBody is the setProfileCommissionAccount body in the shape of the user's
// request and Oracle's sample (docs/ohip-templates/setProfileCommissionAccount.jsonc).
type CommissionAccountBody struct {
	Criteria CommissionAccountCriteria `json:"criteria"`
}

type CommissionAccountCriteria struct {
	HotelID         string   `json:"hotelId"`
	ProfileID       IDRef    `json:"profileId"`
	BankAccountID   IDRef    `json:"bankAccountId"`
	CommissionCode  CodeOnly `json:"commissionCode"`
	ValidatePending bool     `json:"validatePending"`
}

// NewCommissionAccountBody builds the body setting c on cloud profile profileID at hotelID.
func NewCommissionAccountBody(hotelID, profileID string, c CommissionAccount) CommissionAccountBody {
	return CommissionAccountBody{Criteria: CommissionAccountCriteria{
		HotelID:        hotelID,
		ProfileID:      IDRef{ID: profileID, Type: "Profile"},
		BankAccountID:  IDRef{ID: c.BankAccount, Type: "BankAccount"},
		CommissionCode: CodeOnly{Code: c.Code},
	}}
}

// AddCommissionAccountBody is the postProfileCommissionAccount body. No working request exists:
// the PUT's shape got HTTP 500 on the POST twice (UAT 2026-11-04), so this one copies the values
// OPERA returns for an account added in the screen (getProfileCommissionAccount, 2026-11-05):
// profileId with idContext OPERA, bankAccountId type BankAccountId, no validatePending.
type AddCommissionAccountBody struct {
	Criteria AddCommissionAccountCriteria `json:"criteria"`
}

type AddCommissionAccountCriteria struct {
	HotelID        string   `json:"hotelId"`
	ProfileID      OperaID  `json:"profileId"`
	BankAccountID  IDRef    `json:"bankAccountId"`
	CommissionCode CodeOnly `json:"commissionCode"`
}

// OperaID is a cloud ID with its context, as getProfileCommissionAccount returns it.
type OperaID struct {
	ID        string `json:"id"`
	Type      string `json:"type"`
	IDContext string `json:"idContext"`
}

// NewAddCommissionAccountBody builds the body adding c to cloud profile profileID at hotelID.
func NewAddCommissionAccountBody(hotelID, profileID string, c CommissionAccount) AddCommissionAccountBody {
	return AddCommissionAccountBody{Criteria: AddCommissionAccountCriteria{
		HotelID:        hotelID,
		ProfileID:      OperaID{ID: profileID, Type: "Profile", IDContext: "OPERA"},
		BankAccountID:  IDRef{ID: c.BankAccount, Type: "BankAccountId"},
		CommissionCode: CodeOnly{Code: c.Code},
	}}
}
