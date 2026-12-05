package main

import (
	"sort"

	"github.com/openimsdk/chat/pkg/protocol/chat"
)

// row is one stored email (never empty): an attribute's email, or an email
// credential's account. Source names where it is kept.
type row struct {
	Source string
	UserID string
	Email  string
}

// change lowers one user's stored email.
type change struct {
	Source string
	UserID string
	From   string
	To     string
}

// conflict is one lower-case address stored for more than one user: those rows
// are left alone, for someone to decide which account keeps the address.
type conflict struct {
	Email string
	Users []string
}

// plan lists the rows whose email is not stored the way the server now looks it
// up, and the addresses that only differ in case between users. Rows of a
// conflicting address are never changed. Running it again on its own result
// finds nothing to change.
func plan(rows []row) ([]change, []conflict) {
	users := map[string]map[string]bool{}
	for _, r := range rows {
		key := chat.NormalizeEmail(r.Email)
		if users[key] == nil {
			users[key] = map[string]bool{}
		}
		users[key][r.UserID] = true
	}
	var conflicts []conflict
	for email, set := range users {
		if len(set) < 2 {
			continue
		}
		list := make([]string, 0, len(set))
		for user := range set {
			list = append(list, user)
		}
		sort.Strings(list)
		conflicts = append(conflicts, conflict{Email: email, Users: list})
	}
	sort.Slice(conflicts, func(i, j int) bool { return conflicts[i].Email < conflicts[j].Email })
	var changes []change
	for _, r := range rows {
		to := chat.NormalizeEmail(r.Email)
		if to == r.Email || len(users[to]) > 1 {
			continue
		}
		changes = append(changes, change{Source: r.Source, UserID: r.UserID, From: r.Email, To: to})
	}
	return changes, conflicts
}
