package authenticator

import (
	"evsys-back/entity"
	"fmt"
)

// The rules on who may write which account (P-284). An admin may do anything.
// An operator works with regular users only, at an access level not above
// their own: a password or a role set on any other account would be a way to
// sign in with more rights than the operator has. Their own account they may
// edit as long as role and access level stay as they are.
//
// The checks run under the authenticator's lock, on the account as stored and
// before anything in it is changed.

func denied(reason string) error {
	return fmt.Errorf("%w: %s", entity.ErrAccessDenied, reason)
}

// checkManage decides whether the author may write or delete the account: for
// a new user, the account as it would be created.
func checkManage(author, target *entity.User) error {
	if author == nil || !author.IsPowerUser() {
		return denied("insufficient permissions")
	}
	if author.IsAdmin() {
		return nil
	}
	if target.IsPowerUser() {
		return denied("only an admin manages admins and operators")
	}
	return checkLevel(author, target.AccessLevel)
}

func checkLevel(author *entity.User, level int) error {
	if level > author.AccessLevel {
		return denied("access level above your own")
	}
	return nil
}

// checkUpdate decides whether the author may apply the updates to the stored
// account and returns the role and access level to write.
func checkUpdate(author, stored *entity.User, updates *entity.UserUpdate) (string, int, error) {
	// an absent level has always been written as 0
	level := 0
	if updates.AccessLevel != nil {
		level = *updates.AccessLevel
	}

	if author != nil && author.IsPowerUser() && !author.IsAdmin() && author.Username == stored.Username {
		// an empty role or an absent level means "not changed" here, or an
		// operator would lose their role by saving their own name
		if updates.Role != "" && updates.Role != stored.Role {
			return "", 0, denied("you cannot change your own role")
		}
		if updates.AccessLevel != nil && level != stored.AccessLevel {
			return "", 0, denied("you cannot change your own access level")
		}
		return stored.Role, stored.AccessLevel, nil
	}

	if err := checkManage(author, stored); err != nil {
		return "", 0, err
	}
	if !author.IsAdmin() {
		if (&entity.User{Role: updates.Role}).IsPowerUser() {
			return "", 0, denied("only an admin assigns the admin and operator roles")
		}
		if err := checkLevel(author, level); err != nil {
			return "", 0, err
		}
	}
	if level < 0 || level > 10 {
		level = stored.AccessLevel
	}
	return updates.Role, level, nil
}
