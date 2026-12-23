// Package capture receives OXI messages into probe.db: over HTTP from the OXI processor (OXI is
// the client and POSTs one message per request), or from an export folder (watch or replay).
// Every message is masked (card numbers keep their last 4 digits) before anything is written;
// the clear body only lives in memory while it is parsed.
//
// The probe sends no RESULT message back to OXI in this version: a RESULT can carry an
// external reference that OXI may write onto the V5 reservation, which is not proven safe
// (design doc, open question; test on a V5 test property first).
package capture

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/probe/store"
	"oxi2ohip/internal/transform"
)

// Input is one received message and what the transport says about it (HTTP query parameters,
// or nothing for a file). Missing values are taken from the message's <?Label?>.
type Input struct {
	Body                               []byte
	Source, SourceRef                  string
	Property, MessageType, LabelStatus string
	TransactionID                      int64
}

// Result of an ingest.
type Result struct {
	ID       int64
	Dup      bool
	Kind     string
	V5ID     string
	ParseErr string
	Bridge   string // bridge file written (or already there)
}

// Ingester stores messages; BridgeDir, when set, also gets each message as a masked file in the
// layout the migration tool reads today (folder bridge).
type Ingester struct {
	DB        *store.DB
	BridgeDir string
}

// Ingest masks, parses, stores and (with the bridge) writes one message. It returns an error
// only when the message could not be stored, so the HTTP listener answers 500 and OXI resends
// it; a message that does not parse is stored with its parse error (resending would not fix it).
func (in *Ingester) Ingest(ctx context.Context, x Input) (Result, error) {
	if len(bytes.TrimSpace(x.Body)) == 0 {
		return Result{}, fmt.Errorf("empty message")
	}
	lbl := ParseLabel(x.Body)
	if x.Property == "" {
		x.Property = lbl.Property
	}
	if x.MessageType == "" {
		x.MessageType = lbl.MessageType
	}
	if x.LabelStatus == "" {
		x.LabelStatus = lbl.Status
	}
	if x.TransactionID == 0 {
		x.TransactionID = lbl.TransactionID
	}
	masked := oxi.MaskXML(x.Body)
	sum := sha256.Sum256(masked)
	m := store.Message{
		Source: x.Source, SourceRef: x.SourceRef, Property: x.Property, MessageType: strings.ToUpper(x.MessageType),
		LabelStatus: strings.ToUpper(x.LabelStatus), TransactionID: x.TransactionID,
		BodyHash: hex.EncodeToString(sum[:]), XMLMasked: masked,
	}
	f, err := oxi.ParseBytes(x.Body)
	if err != nil {
		m.ParseErr = err.Error()
	} else {
		summarise(f, &m)
	}
	id, dup, err := in.DB.AddMessage(ctx, m)
	if err != nil {
		return Result{}, fmt.Errorf("store message: %w", err)
	}
	res := Result{ID: id, Dup: dup, Kind: m.Kind, V5ID: m.V5ID, ParseErr: m.ParseErr}
	if in.BridgeDir != "" {
		// Also on a repeat: if the file was not written the first time, the resend writes it.
		if res.Bridge, err = in.bridge(m, id); err != nil {
			return res, fmt.Errorf("bridge file: %w", err)
		}
	}
	return res, nil
}

// summarise fills the record keys of a parsed message.
func summarise(f *oxi.File, m *store.Message) {
	m.Kind = string(f.Kind)
	switch f.Kind {
	case oxi.KindReservation:
		r := f.Reservation
		m.V5ID, m.Action = strings.TrimSpace(r.ReservationID), strings.ToUpper(strings.TrimSpace(r.ReservationAction))
		// A share action message has no rate plans and does not describe the stay: it never
		// becomes a record's newest message (same rule as the tool, phase 18e).
		if m.Action == "SHARE" || m.V5ID == "" {
			return
		}
		host, sharers, _, _ := transform.EmbeddedSharers(r, true)
		for _, x := range append([]*oxi.Reservation{host}, sharers...) {
			if rec, ok := reservationRecord(x); ok {
				m.Records = append(m.Records, rec)
			}
		}
	case oxi.KindBlock:
		b := f.Block
		m.V5ID, m.Action = strings.TrimSpace(b.Code), strings.ToUpper(strings.TrimSpace(b.NotificationType))
		if m.V5ID == "" {
			return
		}
		rec := store.Record{Kind: m.Kind, V5ID: m.V5ID, Status: strings.ToUpper(strings.TrimSpace(b.StatusType))}
		rec.Arrival, rec.Departure = span(b.TimeSpan)
		m.Records = append(m.Records, rec)
	case oxi.KindProfile:
		m.V5ID = strings.TrimSpace(f.Profile.ResortProfileID)
		if m.V5ID != "" {
			m.Records = append(m.Records, store.Record{Kind: m.Kind, V5ID: m.V5ID})
		}
	case oxi.KindRate:
		m.V5ID = strings.TrimSpace(f.Rate.Code)
	case oxi.KindPackage:
		m.V5ID = strings.TrimSpace(f.Package.Code)
	}
}

func reservationRecord(x *oxi.Reservation) (store.Record, bool) {
	id := strings.TrimSpace(x.ReservationID)
	if id == "" || len(x.RoomStays) == 0 {
		return store.Record{}, false
	}
	rs := x.RoomStays[0]
	rec := store.Record{Kind: string(oxi.KindReservation), V5ID: id,
		Status:    strings.ToUpper(strings.TrimSpace(rs.ReservationStatusType)),
		RoomType:  strings.TrimSpace(rs.RoomInventoryCode),
		BlockCode: strings.TrimSpace(rs.InventoryBlockCode),
		ShareCode: strings.TrimSpace(rs.ShareCode),
	}
	if len(rs.RatePlans) > 0 {
		rec.RateCode = strings.TrimSpace(rs.RatePlans[0].RatePlanCode)
	}
	ts := rs.TimeSpan
	if ts == nil {
		ts = x.StayDateRange
	}
	rec.Arrival, rec.Departure = span(ts)
	return rec, true
}

// span reads a V5 TimeSpan as arrival and departure (start + number of days; 0 days is a day use).
func span(ts *oxi.TimeSpan) (string, string) {
	if ts == nil {
		return "", ""
	}
	s := strings.TrimSpace(ts.StartTime)
	if len(s) > 10 {
		s = s[:10]
	}
	start, err := time.Parse(time.DateOnly, s)
	if err != nil {
		return "", ""
	}
	n, err := strconv.Atoi(strings.TrimSpace(ts.NumberOfTimeUnits))
	if err != nil || n < 0 {
		return start.Format(time.DateOnly), ""
	}
	return start.Format(time.DateOnly), start.AddDate(0, 0, n).Format(time.DateOnly)
}

// Label is the OXI <?Label property|TYPE|transactionId|STATUS?> instruction.
type Label struct {
	Property, MessageType, Status string
	TransactionID                 int64
}

var labelRe = regexp.MustCompile(`<\?Label\s+([^?]*)\?>`)

// ParseLabel reads the label right after the XML declaration; a message without one gives a
// zero Label.
func ParseLabel(body []byte) Label {
	head := body
	if len(head) > 4096 {
		head = head[:4096]
	}
	m := labelRe.FindSubmatch(head)
	if m == nil {
		return Label{}
	}
	parts := strings.Split(string(m[1]), "|")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	var l Label
	if len(parts) > 0 {
		l.Property = parts[0]
	}
	if len(parts) > 1 {
		l.MessageType = strings.ToUpper(parts[1])
	}
	if len(parts) > 2 {
		l.TransactionID, _ = strconv.ParseInt(parts[2], 10, 64)
	}
	if len(parts) > 3 {
		l.Status = strings.ToUpper(parts[3])
	}
	return l
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9_.-]`)

// bridge writes the masked message into the bridge folder as <property>.<kind>.<transactionId>.xml
// [Guess: the naming of OXI's File System method; the tool reads any .xml and orders by label,
// then file name, so the name does not decide anything]. A different message with the same
// name gets its probe message id appended.
func (in *Ingester) bridge(m store.Message, id int64) (string, error) {
	kind := m.Kind
	if kind == "" {
		kind = strings.ToLower(m.MessageType)
	}
	if kind == "" {
		kind = "unknown"
	}
	prop := m.Property
	if prop == "" {
		prop = "OXI"
	}
	base := unsafeName.ReplaceAllString(prop, "_") + "." + unsafeName.ReplaceAllString(kind, "_") + "."
	if m.TransactionID > 0 {
		base += strconv.FormatInt(m.TransactionID, 10)
	} else {
		base += "m" + strconv.FormatInt(id, 10)
	}
	if err := os.MkdirAll(in.BridgeDir, 0o755); err != nil {
		return "", err
	}
	for _, name := range []string{base + ".xml", base + "." + strconv.FormatInt(id, 10) + ".xml"} {
		path := filepath.Join(in.BridgeDir, name)
		old, err := os.ReadFile(path)
		switch {
		case err == nil && bytes.Equal(old, m.XMLMasked):
			return path, nil
		case err == nil:
			continue // another message holds this name
		case !os.IsNotExist(err):
			return "", err
		}
		return path, writeAtomic(path, m.XMLMasked)
	}
	return "", fmt.Errorf("no free file name for message %d", id)
}

// writeAtomic writes through a temporary file, so the tool never reads half a message. The
// temporary name does not end in .xml, so a folder scan skips it.
func writeAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".probe-*.tmp")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}
