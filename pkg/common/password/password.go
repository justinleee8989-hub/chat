// Package password stores what clients send as a password (the md5 of what the user typed) only
// as a bcrypt hash, so a copy of the database no longer signs anyone in.
package password

import (
	"strings"

	"github.com/openimsdk/tools/errs"
	"go.mongodb.org/mongo-driver/bson"
	"golang.org/x/crypto/bcrypt"
)

// Hash is what the database keeps for a password.
func Hash(sent string) (string, error) {
	if sent == "" {
		return "", errs.ErrArgs.WrapMsg("password is empty")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(sent), bcrypt.DefaultCost)
	if err != nil {
		return "", errs.ErrArgs.WrapMsg("password is too long")
	}
	return string(hash), nil
}

// LegacyFilter finds the stored passwords written before they were hashed: what the client
// sent, kept as it was. HashLegacy replaces them at startup (model.NewAccount, model.NewAdmin).
var LegacyFilter = bson.M{"password": bson.M{"$nin": bson.A{"", nil}, "$not": bson.M{"$regex": `^\$2[aby]\$`}}}

// Verify says whether sent is the password stored as Hash(sent). Anything else stored (empty, or a
// value not hashed) matches nothing.
func Verify(stored, sent string) bool {
	if sent == "" || !strings.HasPrefix(stored, "$2") {
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(stored), []byte(sent)) == nil
}
