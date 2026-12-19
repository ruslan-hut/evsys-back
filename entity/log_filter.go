package entity

import "time"

// LogFilter narrows a log query by time range, charge point and result size.
type LogFilter struct {
	From          *time.Time // Start of the period (inclusive)
	To            *time.Time // End of the period (inclusive)
	ChargePointId string     // Filter by charge point identifier, system and error logs only
	// LocationId keeps the charge points of one location, system and error
	// logs only; core resolves it into ChargePointIds.
	LocationId string
	// ChargePointIds, when not nil, replaces ChargePointId: only these charge
	// points, none at all if empty.
	ChargePointIds []string
	Limit          int64 // Maximum number of records to return
	// Search matches a case-insensitive substring of the record text: text on
	// log messages, info, error code and vendor error code on error records.
	Search string
	// Category matches exactly: feature on the system log (e.g.
	// StatusNotification), category on the backend and payment logs, error
	// code on the error log.
	Category string
	// Level matches exactly: importance on the system log, level on the
	// backend and payment logs. Not applicable to the error log.
	Level string
	// Levels, when not empty, replaces Level: a record at any of them.
	Levels []string
}

// HasFilters reports whether any narrowing criteria are set.
func (f *LogFilter) HasFilters() bool {
	return f != nil && (f.From != nil || f.To != nil || f.ChargePointId != "" || f.LocationId != "" || f.Limit > 0 ||
		f.Search != "" || f.Category != "" || f.Level != "" || len(f.Levels) > 0)
}
