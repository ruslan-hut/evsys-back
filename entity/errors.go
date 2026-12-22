package entity

import "errors"

// ErrNotFound is a sentinel error indicating a requested resource does not
// exist. Producers wrap it (e.g. fmt.Errorf("user %w", entity.ErrNotFound))
// so handlers can map it to HTTP 404 via errors.Is, without comparing
// message strings.
var ErrNotFound = errors.New("not found")

// ErrAccessDenied is a refusal by the rights of the signed-in user. Wrap it so
// the HTTP layer answers 403.
var ErrAccessDenied = errors.New("access denied")

// ErrEnergyUnavailable wraps every failure to read gok-cs - no answer, a
// timeout, a server error, a refused token - so that a site whose battery
// data cannot be read shows an error, never zeros.
var ErrEnergyUnavailable = errors.New("battery and PV data unavailable")

// ErrEnergyQuery wraps a site energy request that cannot be answered as
// asked: no site named, a period or interval out of range.
var ErrEnergyQuery = errors.New("invalid energy request")

// ErrEnergyNotConfigured is returned when this service has no gok-cs
// connection configured.
var ErrEnergyNotConfigured = errors.New("battery and PV data are not configured")

// ErrRoamingUnavailable wraps every failure to get the roaming tariffs from
// Nomadus, an empty list and a zero price included: a wrong price is never
// shown.
var ErrRoamingUnavailable = errors.New("roaming tariffs unavailable")

// ErrRoamingNotConfigured is returned when this service has no Nomadus
// connection configured.
var ErrRoamingNotConfigured = errors.New("roaming tariffs are not configured")
