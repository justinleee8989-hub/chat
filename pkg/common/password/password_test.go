package password

import (
	"strings"
	"testing"
)

func TestHashAndVerify(t *testing.T) {
	sent := "5f4dcc3b5aa765d61d8327deb882cf99"
	stored, err := Hash(sent)
	if err != nil {
		t.Fatal(err)
	}
	if stored == sent || !strings.HasPrefix(stored, "$2") {
		t.Fatalf("stored the password itself")
	}
	if !Verify(stored, sent) {
		t.Fatal("right password refused")
	}
	if Verify(stored, "wrong") || Verify(stored, "") {
		t.Fatal("wrong password accepted")
	}
	// What a copy of the database holds signs nobody in.
	if Verify(stored, stored) {
		t.Fatal("the hash signed in")
	}
	// A value not hashed matches nothing, itself included.
	if Verify(sent, sent) || Verify("", "") {
		t.Fatal("a stored value that is not a hash matched")
	}
	if _, err := Hash(""); err == nil {
		t.Fatal("empty hashed")
	}
	if _, err := Hash(strings.Repeat("a", 73)); err == nil {
		t.Fatal("over bcrypt's limit")
	}
}
