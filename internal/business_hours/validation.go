package businesshours

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/abhinavxd/libredesk/internal/business_hours/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/jmoiron/sqlx/types"
)

func validateHours(name string, hours, holidays types.JSONText) error {
	invalid := func() error { return envelope.NewError(envelope.InputError, "Invalid business hours", nil) }
	if strings.TrimSpace(name) == "" || len([]rune(name)) > 140 {
		return invalid()
	}
	if len(hours) > 0 && string(hours) != "null" {
		var days map[string]models.WorkingHours
		if json.Unmarshal(hours, &days) != nil {
			return invalid()
		}
		for day, h := range days {
			switch day {
			case "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday":
			default:
				return invalid()
			}
			for _, clock := range []string{h.Open, h.Close} {
				if clock == "" {
					continue
				} // Existing closed-day representation.
				parsed, err := time.Parse("15:04", clock)
				if err != nil || parsed.Format("15:04") != clock {
					return invalid()
				}
			}
			if (h.Open == "") != (h.Close == "") {
				return invalid()
			}
		}
	}
	if len(holidays) > 0 && string(holidays) != "null" {
		var values []models.Holiday
		if json.Unmarshal(holidays, &values) != nil {
			return invalid()
		}
		for _, h := range values {
			if _, err := time.Parse("2006-01-02", h.Date); err != nil {
				return invalid()
			}
		}
	}
	return nil
}
