package main

import (
	"reflect"
	"testing"
)

func TestPlanLowersOnlyUnambiguousEmails(t *testing.T) {
	changes, conflicts := plan([]row{
		{UserID: "1", Email: "Name@Mail.com"},
		{UserID: "2", Email: "plain@mail.com"},
		{UserID: "3", Email: " Spaced@Mail.com "},
		{UserID: "4", Email: "Twin@mail.com"},
		{UserID: "5", Email: "twin@MAIL.com"},
	})
	wantChanges := []change{
		{UserID: "1", From: "Name@Mail.com", To: "name@mail.com"},
		{UserID: "3", From: " Spaced@Mail.com ", To: "spaced@mail.com"},
	}
	if !reflect.DeepEqual(changes, wantChanges) {
		t.Fatalf("changes = %#v", changes)
	}
	wantConflicts := []conflict{{Email: "twin@mail.com", Users: []string{"4", "5"}}}
	if !reflect.DeepEqual(conflicts, wantConflicts) {
		t.Fatalf("conflicts = %#v", conflicts)
	}
}

func TestPlanAgainFindsNothing(t *testing.T) {
	changes, conflicts := plan([]row{{UserID: "1", Email: "name@mail.com"}, {UserID: "2", Email: "other@mail.com"}})
	if len(changes) != 0 || len(conflicts) != 0 {
		t.Fatalf("changes = %v, conflicts = %v", changes, conflicts)
	}
}

func TestPlanCountsOneUserOnce(t *testing.T) {
	// The same user's attribute and credential are one owner, not a conflict.
	changes, conflicts := plan([]row{{UserID: "1", Email: "A@b.com"}, {UserID: "1", Email: "a@B.com"}})
	if len(conflicts) != 0 || len(changes) != 2 {
		t.Fatalf("changes = %v, conflicts = %v", changes, conflicts)
	}
}
