package entity

import "time"

type PaymentPlan struct {
	PlanId       string `json:"plan_id" bson:"plan_id" validate:"required"`
	Description  string `json:"description" bson:"description" validate:"omitempty"`
	IsDefault    bool   `json:"is_default" bson:"is_default"` // global default, for all users
	IsActive     bool   `json:"is_active" bson:"is_active"`
	PricePerKwh  int    `json:"price_per_kwh" bson:"price_per_kwh" validate:"min=0"`
	PricePerHour int    `json:"price_per_hour" bson:"price_per_hour" validate:"min=0"`
	StartTime    string `json:"start_time" bson:"start_time" validate:"omitempty"`
	EndTime      string `json:"end_time" bson:"end_time" validate:"omitempty"`
}

// IsFree reports whether a session on the plan costs nothing.
func (p *PaymentPlan) IsFree() bool {
	return p.PricePerKwh == 0 && p.PricePerHour == 0
}

// IsCurrentTimeRange reports whether the plan applies at now. It repeats
// evsys's PaymentPlan.IsCurrentTimeRange, which picks the plan a session is
// billed on: no start and end time - always; only one of them - never; a
// window may run past midnight. The window is wall-clock time in now's
// location, so the caller passes now in the plan time zone (time_zone in the
// config, Europe/Madrid on prod), as evsys does.
func (p *PaymentPlan) IsCurrentTimeRange(now time.Time) bool {
	if p.StartTime == "" && p.EndTime == "" {
		return true
	}
	if p.StartTime == "" || p.EndTime == "" {
		return false
	}
	start, e1 := time.Parse("15:04", p.StartTime)
	end, e2 := time.Parse("15:04", p.EndTime)
	if e1 != nil || e2 != nil {
		return false
	}
	current := now.Hour()*60 + now.Minute()
	startMinute := start.Hour()*60 + start.Minute()
	endMinute := end.Hour()*60 + end.Minute()
	if startMinute <= endMinute {
		return startMinute <= current && current <= endMinute
	}
	return startMinute <= current || current <= endMinute
}
