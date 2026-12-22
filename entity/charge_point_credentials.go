package entity

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
)

const (
	// MinStationPasswordLength is the bound evsys sets too: it is what makes
	// an unsalted fast hash acceptable.
	MinStationPasswordLength = 16
	// MaxStationPasswordLength is the longest password the console sets; the
	// evsys command takes longer ones.
	MaxStationPasswordLength = 20
)

// ErrStationPassword marks a password that breaks the rules. Its text goes to
// the client and to the log, so it never quotes the password.
var ErrStationPassword = errors.New("invalid station password")

// ChargePointCredentials mirrors the evsys entity of the same name: the
// password a charge point connects with, as a hash. evsys reads the collection
// once a minute. The hash is not part of ChargePoint, which is sent to clients.
type ChargePointCredentials struct {
	ChargePointId string    `json:"-" bson:"charge_point_id"`
	PasswordHash  string    `json:"-" bson:"password_hash"`
	UpdatedAt     time.Time `json:"-" bson:"updated_at"`
}

// StationPasswordRequest is the body of PUT /point/{id}/password.
type StationPasswordRequest struct {
	Password string `json:"password"`
}

// StationPasswordStatus tells whether a charge point has a password; neither
// the password nor its hash is ever returned.
type StationPasswordStatus struct {
	ChargePointId string     `json:"charge_point_id"`
	IsSet         bool       `json:"is_set"`
	UpdatedAt     *time.Time `json:"updated_at,omitempty"`
}

// HashStationPassword is the stored form of a password, the same as evsys
// stationauth.HashPassword: lower-case hex of its SHA-256.
func HashStationPassword(password string) string {
	sum := sha256.Sum256([]byte(password))
	return hex.EncodeToString(sum[:])
}

// ValidateStationPassword applies the rules of evsys
// stationauth.ValidatePassword plus an upper bound. A letter outside a-f is
// required because a charge point may take a hex string for an encoded key and
// send its bytes instead.
func ValidateStationPassword(password string) error {
	hexOnly := true
	for _, r := range password {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'f', r >= 'A' && r <= 'F':
		case r >= 'g' && r <= 'z', r >= 'G' && r <= 'Z':
			hexOnly = false
		default:
			return fmt.Errorf("%w: only latin letters and digits are allowed", ErrStationPassword)
		}
	}
	if len(password) < MinStationPasswordLength || len(password) > MaxStationPasswordLength {
		return fmt.Errorf("%w: must be %d to %d characters long", ErrStationPassword,
			MinStationPasswordLength, MaxStationPasswordLength)
	}
	if hexOnly {
		return fmt.Errorf("%w: must contain a letter outside a-f", ErrStationPassword)
	}
	return nil
}
