package transform

// Update missing data on AR accounts (phase 44): the AR type and credit limit (putAccount, 44a)
// and AR notes (postAccountComment, 44b). The bodies are the user's working requests
// (docs/ohip-templates/putAccount.jsonc, postAccountComment.jsonc). Pure functions: the account
// is read by the caller (getAccount) and parsed here.

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// ARNoteType is the comment type and notification location of an AR note.
const ARNoteType = "AR_NOTES"

// CloudARAccount is what phase 44 reads from getAccount (fetchInstructions Account, Comments).
type CloudARAccount struct {
	AccountNo, ProfileID, HotelID, AddressID, Type string
	CreditLimit                                    *float64
	Restricted, BatchStatement, EmailReminders     *bool
	Primary, Permanent                             *bool
	// Keep holds the values putAccount does not send (name, contact, email, ...): the AR type
	// read-back checks they are still there (a PUT must not clear them).
	Keep  map[string]string
	Notes []CloudARNote
}

// CloudARNote is one comment of an AR account.
type CloudARNote struct{ ID, Type, Title, Text string }

// ParseCloudARAccount reads a getAccount answer.
func ParseCloudARAccount(raw []byte) (*CloudARAccount, error) {
	var b struct {
		AccountDetails struct {
			HotelID     string `json:"hotelId"`
			AccountName string `json:"accountName"`
			AccountNo   string `json:"accountNo"`
			ProfileID   *struct {
				ID string `json:"id"`
			} `json:"profileId"`
			CreditLimit *struct {
				Amount *float64 `json:"amount"`
			} `json:"creditLimit"`
			ContactName    string `json:"contactName"`
			PaymentDueDays string `json:"paymentDueDays"`
			Address        *struct {
				ID string `json:"id"`
			} `json:"address"`
			Email *struct {
				Email struct {
					EmailAddress string `json:"emailAddress"`
				} `json:"email"`
			} `json:"email"`
			Telephones []struct {
				Telephone struct {
					PhoneNumber string `json:"phoneNumber"`
				} `json:"telephone"`
			} `json:"telephones"`
			Notes []struct {
				ID      json.RawMessage `json:"id"`
				Comment *struct {
					Text *struct {
						Value string `json:"value"`
					} `json:"text"`
					CommentTitle string `json:"commentTitle"`
					Type         string `json:"type"`
				} `json:"comment"`
			} `json:"notes"`
			Status *struct {
				Restricted *bool `json:"restricted"`
			} `json:"status"`
			BatchStatement           *bool  `json:"batchStatement"`
			EmailStatementsReminders *bool  `json:"emailStatementsReminders"`
			Primary                  *bool  `json:"primary"`
			Type                     string `json:"type"`
			Permanent                *bool  `json:"permanent"`
		} `json:"accountDetails"`
	}
	if err := json.Unmarshal(raw, &b); err != nil {
		return nil, fmt.Errorf("AR account: %w", err)
	}
	d := b.AccountDetails
	a := &CloudARAccount{
		AccountNo: d.AccountNo, HotelID: d.HotelID, Type: d.Type,
		BatchStatement: d.BatchStatement, EmailReminders: d.EmailStatementsReminders,
		Primary: d.Primary, Permanent: d.Permanent,
		Keep: map[string]string{"accountName": d.AccountName, "contactName": d.ContactName, "paymentDueDays": d.PaymentDueDays},
	}
	if d.ProfileID != nil {
		a.ProfileID = d.ProfileID.ID
	}
	if d.CreditLimit != nil {
		a.CreditLimit = d.CreditLimit.Amount
	}
	if d.Address != nil {
		a.AddressID = d.Address.ID
	}
	if d.Status != nil {
		a.Restricted = d.Status.Restricted
	}
	if d.Email != nil {
		a.Keep["email"] = d.Email.Email.EmailAddress
	}
	var phones []string
	for _, t := range d.Telephones {
		phones = append(phones, t.Telephone.PhoneNumber)
	}
	sort.Strings(phones)
	a.Keep["telephones"] = strings.Join(phones, ",")
	for _, n := range d.Notes {
		if n.Comment == nil {
			continue
		}
		note := CloudARNote{ID: rawID(n.ID), Type: n.Comment.Type, Title: n.Comment.CommentTitle}
		if n.Comment.Text != nil {
			note.Text = n.Comment.Text.Value
		}
		a.Notes = append(a.Notes, note)
	}
	return a, nil
}

// rawID reads an id given as a string or as {"id": ...}.
func rawID(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var o struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(raw, &o) == nil {
		return o.ID
	}
	return ""
}

// ARTypeKey is the content key of an AR type line: the type, and the credit limit when given.
func ARTypeKey(accountType string, credit *float64) string {
	k := "type=" + strings.ToUpper(strings.TrimSpace(accountType))
	if credit != nil {
		k += "|credit=" + strconv.FormatFloat(*credit, 'f', -1, 64)
	}
	return k
}

// ARNoteKey is the content key of an AR note: type, title and text, case and spaces aside.
func ARNoteKey(noteType, title, text string) string {
	return strings.ToUpper(strings.TrimSpace(noteType)) + "|" + norm(title) + "|" + norm(text)
}

type arProfileRef struct {
	Type      string `json:"type"`
	IDContext string `json:"idContext"`
	ID        string `json:"id"`
}

type arAmount struct {
	Amount float64 `json:"amount"`
}

type arAddressRef struct {
	ID   string `json:"id"`
	Type string `json:"type"`
}

type arStatus struct {
	Restricted bool `json:"restricted"`
}

// ARAccountTypeBody is the putAccount body.
type ARAccountTypeBody struct {
	AccountDetails struct {
		HotelID                  string        `json:"hotelId"`
		AccountNo                string        `json:"accountNo"`
		ProfileID                arProfileRef  `json:"profileId"`
		CreditLimit              *arAmount     `json:"creditLimit,omitempty"`
		Address                  *arAddressRef `json:"address,omitempty"`
		Status                   arStatus      `json:"status"`
		BatchStatement           bool          `json:"batchStatement"`
		EmailStatementsReminders bool          `json:"emailStatementsReminders"`
		Primary                  bool          `json:"primary"`
		Type                     string        `json:"type"`
		Permanent                bool          `json:"permanent"`
	} `json:"accountDetails"`
}

func boolOr(p *bool, def bool) bool {
	if p == nil {
		return def
	}
	return *p
}

// NewARAccountTypeBody builds the putAccount body from the account as read: only the type and,
// when given, the credit limit change. Every flag is the account's own; one the read leaves out
// takes the template's value. A missing type, account number or profile is an error (never "").
func NewARAccountTypeBody(hotelID string, a *CloudARAccount, accountType string, credit *float64) (*ARAccountTypeBody, error) {
	accountType = strings.ToUpper(strings.TrimSpace(accountType))
	switch {
	case accountType == "":
		return nil, fmt.Errorf("AR type is empty")
	case a == nil || a.AccountNo == "":
		return nil, fmt.Errorf("the AR account read has no account number")
	case a.ProfileID == "":
		return nil, fmt.Errorf("AR account %s has no profile", a.AccountNo)
	}
	var b ARAccountTypeBody
	d := &b.AccountDetails
	d.HotelID, d.AccountNo, d.Type = hotelID, a.AccountNo, accountType
	d.ProfileID = arProfileRef{Type: "Profile", IDContext: "OPERA", ID: a.ProfileID}
	if credit == nil {
		credit = a.CreditLimit
	}
	if credit != nil {
		d.CreditLimit = &arAmount{Amount: *credit}
	}
	if a.AddressID != "" {
		d.Address = &arAddressRef{ID: a.AddressID, Type: "Address"}
	}
	d.Status.Restricted = boolOr(a.Restricted, false)
	d.BatchStatement = boolOr(a.BatchStatement, true)
	d.EmailStatementsReminders = boolOr(a.EmailReminders, false)
	d.Primary = boolOr(a.Primary, true)
	d.Permanent = boolOr(a.Permanent, true)
	return &b, nil
}

type arCommentText struct {
	Value    string `json:"value"`
	Language string `json:"language"`
}

// ARNoteBody is the postAccountComment body.
type ARNoteBody struct {
	CommentInfo struct {
		Comment struct {
			Text                 arCommentText `json:"text"`
			CommentTitle         string        `json:"commentTitle,omitempty"`
			NotificationLocation string        `json:"notificationLocation"`
			Type                 string        `json:"type"`
			Internal             bool          `json:"internal"`
			HotelID              string        `json:"hotelId"`
		} `json:"comment"`
		HotelID   string       `json:"hotelId"`
		AccountID arAddressRef `json:"accountId"`
		AccountNo string       `json:"accountNo"`
		ProfileID arProfileRef `json:"profileId"`
	} `json:"commentInfo"`
}

// NewARNoteBody builds one AR_NOTES comment of an account. An empty title is left out.
func NewARNoteBody(hotelID, accountID string, a *CloudARAccount, title, text string) (*ARNoteBody, error) {
	switch {
	case strings.TrimSpace(text) == "":
		return nil, fmt.Errorf("AR note text is empty")
	case a == nil || a.AccountNo == "":
		return nil, fmt.Errorf("the AR account read has no account number")
	case a.ProfileID == "":
		return nil, fmt.Errorf("AR account %s has no profile", a.AccountNo)
	}
	var b ARNoteBody
	c := &b.CommentInfo
	c.Comment.Text = arCommentText{Value: text, Language: "en"}
	c.Comment.CommentTitle = title
	c.Comment.NotificationLocation, c.Comment.Type = ARNoteType, ARNoteType
	c.Comment.HotelID, c.HotelID = hotelID, hotelID
	c.AccountID = arAddressRef{ID: accountID, Type: "AccountId"}
	c.AccountNo = a.AccountNo
	c.ProfileID = arProfileRef{Type: "Profile", IDContext: "OPERA", ID: a.ProfileID}
	return &b, nil
}
