package integration

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
	_ "time/tzdata"

	"poligon/environment/pkg/api"
)

const ordersVersionID = "2b378af7-6084-49e7-8997-914afc1131ae"

type problem struct{ path, code string }

func (p problem) Error() string { return p.path + ": " + p.code }

func (f *initial) prepare(clock, zone, actor string) error {
	loc := time.UTC
	if zone != "" {
		var err error
		loc, err = time.LoadLocation(zone)
		if err != nil || zone == "Local" {
			return problem{"business_timezone", "invalid_timezone"}
		}
	}
	if clock != "" {
		t, err := time.Parse(time.RFC3339Nano, clock)
		if err != nil || t.IsZero() {
			return problem{"virtual_clock", "invalid_clock"}
		}
		f.clock = t.In(loc)
	}
	clients := map[string]bool{}
	for i, c := range f.Clients {
		if strings.TrimSpace(c.ID) == "" || clients[c.ID] {
			return problem{fmt.Sprintf("clients[%d].id", i), "invalid_client_id"}
		}
		clients[c.ID] = true
	}
	if actor != "" && !clients[actor] {
		return problem{"actor_customer_ref", "unknown_client"}
	}
	var list []json.RawMessage
	if f.Orders != nil {
		if json.Unmarshal(f.Orders, &list) != nil || list == nil {
			return problem{"orders", "invalid_type"}
		}
		if len(list) > 100 {
			return problem{"orders", "too_many"}
		}
	}
	slots := map[string]api.Slot{}
	for i, s := range f.Slots {
		path := fmt.Sprintf("slots[%d].", i)
		if strings.TrimSpace(s.ID) == "" || slots[s.ID].ID != "" {
			return problem{path + "id", "invalid_slot_id"}
		}
		if len(list) > 0 {
			if !validDate(s.Date) {
				return problem{path + "date", "invalid_date"}
			}
			if !validWindow(s.Date, s.StartTime+"-"+s.EndTime, loc) {
				return problem{path + "start_time", "invalid_window"}
			}
		}
		slots[s.ID] = s
	}
	if f.Orders == nil {
		return nil
	}
	seen, booked := map[string]bool{}, map[string]bool{}
	for i, raw := range list {
		var row map[string]any
		if json.Unmarshal(raw, &row) != nil || row == nil {
			return problem{fmt.Sprintf("orders[%d]", i), "invalid_type"}
		}
		path := fmt.Sprintf("orders[%d].", i)
		for key := range row {
			switch key {
			case "id", "client_id", "address", "date", "time_window", "status", "version", "slot_id":
			default:
				return problem{path + key, "unsupported"}
			}
		}
		for _, key := range []string{"id", "client_id", "address", "date", "time_window", "status", "slot_id"} {
			v, ok := row[key]
			if !ok && key == "slot_id" {
				continue
			}
			str, ok := v.(string)
			if !ok || strings.TrimSpace(str) == "" {
				return problem{path + key, "required_string"}
			}
		}
		n, ok := row["version"].(float64)
		if !ok || n < 1 || n > 9007199254740991 || float64(int64(n)) != n {
			return problem{path + "version", "invalid_version"}
		}
		var o api.Order
		if err := decodeFields(row, &o); err != nil {
			return problem{path + "version", "invalid_version"}
		}
		if seen[o.ID] {
			return problem{path + "id", "duplicate_id"}
		}
		seen[o.ID] = true
		if !clients[o.ClientID] {
			return problem{path + "client_id", "unknown_client"}
		}
		if o.Status != api.OrderStatusActive && o.Status != api.OrderStatusCancelled {
			return problem{path + "status", "invalid_status"}
		}
		if !validDate(o.Date) {
			return problem{path + "date", "invalid_date"}
		}
		if !validWindow(o.Date, o.TimeWindow, loc) {
			return problem{path + "time_window", "invalid_window"}
		}
		if o.SlotID != "" {
			s, ok := slots[o.SlotID]
			if !ok {
				return problem{path + "slot_id", "unknown_slot"}
			}
			if o.Date != s.Date {
				return problem{path + "date", "slot_mismatch"}
			}
			if o.TimeWindow != s.StartTime+"-"+s.EndTime {
				return problem{path + "time_window", "slot_mismatch"}
			}
			if o.Status == api.OrderStatusActive {
				if booked[s.ID] || (!s.IsAvailable && s.ReservedBy != o.ID) || (s.ReservedBy != "" && s.ReservedBy != o.ID) {
					return problem{path + "slot_id", "slot_occupied"}
				}
				booked[s.ID] = true
			}
		}
		f.seed = append(f.seed, o)
	}
	for i, s := range f.Slots {
		if s.ReservedBy != "" && !booked[s.ID] && len(list) > 0 {
			return problem{fmt.Sprintf("slots[%d].reserved_by", i), "invalid_reservation"}
		}
	}
	return nil
}
func validDate(d string) bool { _, err := time.Parse(time.DateOnly, d); return err == nil }
func validWindow(date, window string, loc *time.Location) bool {
	a, b, ok := strings.Cut(window, "-")
	if !ok || a >= b {
		return false
	}
	for _, v := range []string{a, b} {
		const layout = "2006-01-02 15:04"
		raw := date + " " + v
		t, err := time.ParseInLocation(layout, raw, loc)
		if err != nil || t.Format(layout) != raw {
			return false
		}
	}
	return true
}
