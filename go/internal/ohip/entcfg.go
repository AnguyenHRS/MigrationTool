package ohip

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"oxi2ohip/internal/ohip/gen/entcfg"
)

// OperaSetting is one OPERA Controls setting as getOperaSettings returns it (phase 26a).
type OperaSetting struct {
	Group     string `json:"group"`
	Name      string `json:"name"`
	Value     string `json:"value"`
	ValueType string `json:"valueType,omitempty"`
	LevelType string `json:"levelType,omitempty"`
	HotelID   string `json:"hotelId,omitempty"`
	Type      string `json:"type,omitempty"`   // Function, Parameter or Setting
	Parent    string `json:"parent,omitempty"` // the function a nested setting belongs to
}

// GetOperaSettings reads the hotel's OPERA Controls settings whose name matches wildcard
// (entcfg getOperaSettings; read-only).
func (c *Client) GetOperaSettings(ctx context.Context, wildcard string) ([]OperaSetting, error) {
	var body entcfg.OperaSettingsDetails
	params := &entcfg.GetOperaSettingsParams{HotelId: ptr(c.cfg.HotelID)}
	if wildcard != "" {
		params.ParameterNameWildCard = ptr(wildcard)
	}
	if err := decode("getOperaSettings", &body)(c.entcfg.GetOperaSettings(ctx, params)); err != nil {
		return nil, err
	}
	return operaSettings(body), nil
}

// operaSettings flattens the groups of a getOperaSettings response.
func operaSettings(body entcfg.OperaSettingsDetails) []OperaSetting {
	var out []OperaSetting
	if body.Groups == nil {
		return out
	}
	for _, g := range *body.Groups {
		if g.AppSettings == nil {
			continue
		}
		for _, s := range *g.AppSettings {
			o := OperaSetting{Group: deref(g.GroupName), Name: deref(s.Name), Value: deref(s.Value), HotelID: deref(s.HotelId)}
			if s.ValueType != nil {
				o.ValueType = string(*s.ValueType)
			}
			if s.LevelType != nil {
				o.LevelType = string(*s.LevelType)
			}
			if s.Type != nil {
				o.Type = string(*s.Type)
			}
			out = append(out, o)
			// A function carries its own settings nested under it.
			if s.Settings == nil {
				continue
			}
			for _, n := range *s.Settings {
				no := OperaSetting{Group: o.Group, Parent: o.Name, Name: deref(n.Name), Value: deref(n.Value), HotelID: deref(n.HotelId), LevelType: o.LevelType}
				if n.ValueType != nil {
					no.ValueType = string(*n.ValueType)
				}
				if n.Type != nil {
					no.Type = string(*n.Type)
				}
				out = append(out, no)
			}
		}
	}
	return out
}

// OPERA Controls names of the child buckets, found by the phase 26a probe on HRSSG
// (docs/child-ages.md): the function CHILD_RATES ("Child Rates By Defined Buckets", Y/N) holds
// MIN_CHILD_AGE_BUCKETn and MAX_CHILD_AGE_BUCKETn (integers, both ends included). Rate buckets
// 4 and 5 only have labels (CHILD4_LABEL, CHILD5_LABEL), no ages, so they are not read.
const (
	childRatesFunction = "CHILD_RATES"
	childBucketsMax    = 3
)

// GetChildBuckets reads OPERA Cloud's child buckets: [[min,max], …], or [] when the buckets
// are off (read-only).
func (c *Client) GetChildBuckets(ctx context.Context) ([][]int, error) {
	settings, err := c.GetOperaSettings(ctx, "CHILD")
	if err != nil {
		return nil, err
	}
	return ChildBuckets(settings)
}

// ChildBuckets builds the buckets from the settings. Anything it cannot read for certain (the
// function missing, half a range, a value that is not a number, a gap) is an error: buckets are
// never guessed.
func ChildBuckets(settings []OperaSetting) ([][]int, error) {
	byName := map[string]string{}
	found := false
	for _, s := range settings {
		if s.Name == childRatesFunction && s.Parent == "" {
			found = true
			byName[s.Name] = s.Value
		} else if s.Parent == childRatesFunction {
			byName[s.Name] = strings.TrimSpace(s.Value)
		}
	}
	if !found {
		return nil, fmt.Errorf("OPERA Controls setting %s not found", childRatesFunction)
	}
	switch byName[childRatesFunction] {
	case "N":
		return [][]int{}, nil
	case "Y":
	default:
		return nil, fmt.Errorf("%s is %q, want Y or N", childRatesFunction, byName[childRatesFunction])
	}
	buckets := [][]int{}
	ended := 0 // the first bucket without a range
	for n := 1; n <= childBucketsMax; n++ {
		minName, maxName := fmt.Sprintf("MIN_CHILD_AGE_BUCKET%d", n), fmt.Sprintf("MAX_CHILD_AGE_BUCKET%d", n)
		lo, hi := byName[minName], byName[maxName]
		if lo == "" && hi == "" {
			if ended == 0 {
				ended = n
			}
			continue
		}
		if ended != 0 {
			return nil, fmt.Errorf("child bucket %d has no ages but bucket %d has", ended, n)
		}
		if lo == "" || hi == "" {
			return nil, fmt.Errorf("child bucket %d: %s %q, %s %q: both are needed", n, minName, lo, maxName, hi)
		}
		a, errA := strconv.Atoi(lo)
		b, errB := strconv.Atoi(hi)
		if errA != nil || errB != nil {
			return nil, fmt.Errorf("child bucket %d: ages %q-%q are not whole numbers", n, lo, hi)
		}
		if a < 0 || a > b {
			return nil, fmt.Errorf("child bucket %d: ages %d-%d, need 0 <= min <= max", n, a, b)
		}
		if k := len(buckets); k > 0 && a <= buckets[k-1][1] {
			return nil, fmt.Errorf("child bucket %d (%d-%d) overlaps bucket %d", n, a, b, k)
		}
		buckets = append(buckets, []int{a, b})
	}
	if len(buckets) == 0 {
		return nil, fmt.Errorf("%s is on but no bucket has ages", childRatesFunction)
	}
	return buckets, nil
}
