// Package identity represents the trusted subject bound to a business query or action.
package identity

// Subject preserves the type of an explicit numeric binding or a username.
type Subject struct {
	Number   int64
	Username string
}

func Resolve(number int64, username string) Subject {
	if number != 0 {
		return Subject{Number: number}
	}
	return Subject{Username: username}
}

func (s Subject) Value() any {
	if s.Username != "" {
		return s.Username
	}
	return s.Number
}
