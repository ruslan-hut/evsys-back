package entity

import (
	"evsys-back/internal/lib/validate"
	"net/http"
	"time"
)

const (
	roleAdmin    = "admin"
	roleOperator = "operator"
)

type User struct {
	Username       string    `json:"username" bson:"username" validate:"omitempty"`
	Password       string    `json:"password" bson:"password" validate:"required"`
	Name           string    `json:"name" bson:"name" validate:"omitempty"`
	Role           string    `json:"role" bson:"role" validate:"omitempty,user_role"`
	AccessLevel    int       `json:"access_level" bson:"access_level" validate:"omitempty,min=0,max=10"`
	Email          string    `json:"email" bson:"email" validate:"omitempty,email_rfc"`
	PaymentPlan    string    `json:"payment_plan" bson:"payment_plan" validate:"omitempty"`
	Group          string    `json:"group" bson:"group" validate:"omitempty"`
	Token          string    `json:"token" bson:"token" validate:"omitempty"`
	UserId         string    `json:"user_id" bson:"user_id" validate:"omitempty"`
	DateRegistered time.Time `json:"date_registered" bson:"date_registered" validate:"omitempty"`
	LastSeen       time.Time `json:"last_seen" bson:"last_seen" validate:"omitempty"`

	WarningEmailsEnabled bool   `json:"warning_emails_enabled" bson:"warning_emails_enabled" validate:"omitempty"`
	WarningEmail         string `json:"warning_email" bson:"warning_email" validate:"omitempty,email_rfc"`
}

type UserInfo struct {
	Username       string    `json:"username" bson:"username"`
	Name           string    `json:"name" bson:"name"`
	Role           string    `json:"role" bson:"role"`
	AccessLevel    int       `json:"access_level" bson:"access_level"`
	Email          string    `json:"email" bson:"email"`
	DateRegistered time.Time `json:"date_registered" bson:"date_registered"`
	LastSeen       time.Time `json:"last_seen" bson:"last_seen"`

	WarningEmailsEnabled bool   `json:"warning_emails_enabled" bson:"warning_emails_enabled"`
	WarningEmail         string `json:"warning_email" bson:"warning_email"`

	PaymentPlans   []*PaymentPlan   `json:"payment_plans" bson:"payment_plans"`
	UserTags       []*UserTag       `json:"user_tags" bson:"user_tags"`
	PaymentMethods []*PaymentMethod `json:"payment_methods" bson:"payment_methods"`
}

func (u *User) Bind(_ *http.Request) error {
	return validate.Struct(u)
}

// UserRegistration is what a person may send about themselves when signing up
// without a token. Role, access level, plan and group are the server's to set:
// they are not here, so old clients sending them are neither obeyed nor
// refused (P-284).
type UserRegistration struct {
	Username string `json:"username" validate:"omitempty"`
	Password string `json:"password" validate:"required"`
	Name     string `json:"name" validate:"omitempty"`
	Email    string `json:"email" validate:"omitempty,email_rfc"`
	Token    string `json:"token" validate:"omitempty"` // invite code
}

func (u *UserRegistration) Bind(_ *http.Request) error {
	return validate.Struct(u)
}

// User returns a user carrying only the registration fields.
func (u *UserRegistration) User() *User {
	return &User{
		Username: u.Username,
		Password: u.Password,
		Name:     u.Name,
		Email:    u.Email,
		Token:    u.Token,
	}
}

// UserUpdate is used for update requests where password is optional
type UserUpdate struct {
	Name        string `json:"name" validate:"omitempty"`
	Email       string `json:"email" validate:"omitempty,email_rfc"`
	Password    string `json:"password" validate:"omitempty,min=6"`
	Role        string `json:"role" validate:"omitempty,user_role"`
	AccessLevel *int   `json:"access_level" validate:"omitempty,min=0,max=10"`
	PaymentPlan string `json:"payment_plan" validate:"omitempty"`

	WarningEmailsEnabled bool   `json:"warning_emails_enabled" validate:"omitempty"`
	WarningEmail         string `json:"warning_email" validate:"omitempty,email_rfc"`
}

func (u *UserUpdate) Bind(_ *http.Request) error {
	return validate.Struct(u)
}

func (u *User) IsAdmin() bool {
	return u.Role == roleAdmin
}

func (u *User) IsPowerUser() bool {
	return u.Role == roleAdmin || u.Role == roleOperator
}
