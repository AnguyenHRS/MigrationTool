package orchestrator

import (
	"context"
	"encoding/json"
	"fmt"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/transform"
)

// The fake's cloud reservation document (phase 19c), with OPERA's putReservation rules as seen on
// UAT and in Oracle's samples: a note, trace or alert with its id is changed in place, one
// without an id is added; a package with its internalId is changed, one without is added;
// preferences are added; a payment method replaces the one of its folio window; the guest list
// replaces the reservation's.

// resLists are the reservation lists the fake keeps, with the id field of their entries.
var resLists = map[string]string{"comments": "id", "traces": "id", "alerts": "id", "reservationPackages": "internalId"}

func (f *fakeCloud) newSubID() string {
	f.subIDs++
	return fmt.Sprint(5000 + f.subIDs)
}

// storeResDoc keeps a created reservation as getReservation would return it.
func (f *fakeCloud) storeResDoc(id string, r transform.ReservationItem) {
	raw, _ := json.Marshal(r)
	var doc map[string]any
	json.Unmarshal(raw, &doc)
	for _, k := range []string{"roomStay", "reservationStatus", "externalReferences", "overrideRoomOwnership", "overrideRotationRoom"} {
		delete(doc, k)
	}
	for k := range resLists {
		list, _ := doc[k].([]any)
		doc[k] = []any{}
		f.addToList(doc, k, list)
	}
	if f.resDocs == nil {
		f.resDocs = map[string]map[string]any{}
	}
	f.resDocs[id] = doc
}

func (f *fakeCloud) addToList(doc map[string]any, key string, entries []any) {
	idField := resLists[key]
	list, _ := doc[key].([]any)
	for _, e := range entries {
		m, _ := e.(map[string]any)
		if id, ok := m[idField]; ok && id != "" {
			for i, old := range list {
				if fmt.Sprint(old.(map[string]any)[idField]) == fmt.Sprint(id) {
					list[i] = m
				}
			}
			continue
		}
		m[idField] = f.newSubID()
		if key == "comments" {
			m["type"] = "Comment"
		}
		list = append(list, m)
	}
	doc[key] = list
}

// applyResUpdate changes the document by a putReservation body.
func (f *fakeCloud) applyResUpdate(id string, body []byte) {
	doc, ok := f.resDocs[id]
	if !ok {
		return
	}
	var b struct {
		Reservations []map[string]any `json:"reservations"`
	}
	if json.Unmarshal(body, &b) != nil || len(b.Reservations) != 1 {
		return
	}
	r := b.Reservations[0]
	for k := range resLists {
		if list, ok := r[k].([]any); ok {
			f.addToList(doc, k, list)
		}
	}
	if groups, ok := r["preferenceCollection"].([]any); ok {
		have, _ := doc["preferenceCollection"].([]any)
		doc["preferenceCollection"] = append(have, groups...)
	}
	if pms, ok := r["reservationPaymentMethods"].([]any); ok {
		have, _ := doc["reservationPaymentMethods"].([]any)
		for _, pm := range pms {
			w := pm.(map[string]any)["folioView"]
			kept := have[:0]
			for _, h := range have {
				if fmt.Sprint(h.(map[string]any)["folioView"]) != fmt.Sprint(w) {
					kept = append(kept, h)
				}
			}
			have = append(kept, pm)
		}
		doc["reservationPaymentMethods"] = have
	}
	if g, ok := r["reservationGuests"]; ok {
		doc["reservationGuests"] = g
	}
}

func (f *fakeCloud) ReservationForUpdate(_ context.Context, id string) (json.RawMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.resReads++
	doc, ok := f.resDocs[id]
	if !ok {
		return nil, &ohip.HTTPError{Op: "getReservation", Status: 404, Detail: "reservation not found"}
	}
	out := map[string]any{}
	for k, v := range doc {
		out[k] = v
	}
	out["reservationStatus"] = f.stays[id].Status
	var stay map[string]any
	json.Unmarshal(f.roomStays[id], &stay)
	if stay != nil {
		stay["currentRoomInfo"] = map[string]any{"roomId": f.stays[id].Room}
	}
	out["roomStay"] = stay
	return json.Marshal(out)
}
