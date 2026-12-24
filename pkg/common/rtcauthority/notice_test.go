package rtcauthority

import (
	"context"
	"reflect"
	"testing"
	"time"
)

// step applies change to st and returns the notices it calls for.
func step(t *testing.T, st *State, change func(*State) error) []CallNotice {
	t.Helper()
	before := statuses(st)
	if err := change(st); err != nil {
		t.Fatal(err)
	}
	return changedCalls(before, st)
}

func TestNoticesFollowAOneToOneCall(t *testing.T) {
	st := &State{Calls: map[string]*Call{}}
	got := step(t, st, func(s *State) error { _, err := s.Create("r", "a", "b", "", 1000); return err })
	if want := []CallNotice{{Room: "r", Status: "ringing", Users: []string{"b"}, Callee: "b", Caller: "a"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ringing: %+v", got)
	}
	got = step(t, st, func(s *State) error { _, err := s.Action("r", "b", "accept", 1001); return err })
	if want := []CallNotice{{Room: "r", Status: "accepted", Users: []string{"a", "b"}, Callee: "b", Caller: "a", Rang: true}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("accepted: %+v", got)
	}
	// A heartbeat changes nothing anyone needs to hear about.
	if got = step(t, st, func(s *State) error { _, err := s.Action("r", "a", "heartbeat", 1002); return err }); len(got) != 0 {
		t.Fatalf("heartbeat: %+v", got)
	}
	got = step(t, st, func(s *State) error { _, err := s.Action("r", "a", "end", 1003); return err })
	if want := []CallNotice{{Room: "r", Status: "ended", Users: []string{"a", "b"}, Callee: "b", Caller: "a"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ended: %+v", got)
	}
	// Ending it again, or listing calls, says nothing more.
	if got = step(t, st, func(s *State) error { _, err := s.Action("r", "b", "end", 1004); return err }); len(got) != 0 {
		t.Fatalf("ended twice: %+v", got)
	}
}

func TestNoticesForCallsEndedWithoutAnyoneActing(t *testing.T) {
	st := &State{Calls: map[string]*Call{}}
	step(t, st, func(s *State) error { _, err := s.Create("r", "a", "b", "", 1000); return err })
	got := step(t, st, func(s *State) error { s.Sweep(1000 + RingMS); return nil })
	if want := []CallNotice{{Room: "r", Status: "missed", Users: []string{"a", "b"}, Callee: "b", Caller: "a", Rang: true}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("missed: %+v", got)
	}
	got = step(t, st, func(s *State) error { _, err := s.Create("c", "a", "b", "", 50000); return err })
	if len(got) != 1 || got[0].Status != "ringing" {
		t.Fatalf("second call: %+v", got)
	}
	got = step(t, st, func(s *State) error { _, err := s.Action("c", "a", "cancel", 50001); return err })
	if want := []CallNotice{{Room: "c", Status: "canceled", Users: []string{"a", "b"}, Callee: "b", Caller: "a", Rang: true}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("canceled: %+v", got)
	}
}

func TestGroupCallsAreNoticedOnlyWhenTheyEnd(t *testing.T) {
	st := &State{Calls: map[string]*Call{}}
	if got := step(t, st, func(s *State) error { _, err := s.Create("g", "a", "", "group", 1000); return err }); len(got) != 0 {
		t.Fatalf("started: %+v", got)
	}
	if got := step(t, st, func(s *State) error { _, err := s.Action("g", "b", "join", 1001); return err }); len(got) != 0 {
		t.Fatalf("joined: %+v", got)
	}
	if got := step(t, st, func(s *State) error { _, err := s.Action("g", "b", "leave", 1002); return err }); len(got) != 0 {
		t.Fatalf("one left: %+v", got)
	}
	got := step(t, st, func(s *State) error { _, err := s.Action("g", "a", "leave", 1003); return err })
	if want := []CallNotice{{Room: "g", Status: "ended", GroupID: "group"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ended: %+v", got)
	}
}

func TestServiceSendsNoticesOnceItsUpdateCommits(t *testing.T) {
	sent := make(chan CallNotice, 4)
	svc := &Service{Store: newMemoryStateRepository(State{Calls: map[string]*Call{}}), Notify: func(_ context.Context, n CallNotice) error {
		sent <- n
		return nil
	}}
	if err := svc.update(context.Background(), func(st *State) error { _, err := st.Create("r", "a", "b", "", time.Now().UnixMilli()); return err }); err != nil {
		t.Fatal(err)
	}
	select {
	case n := <-sent:
		if n.Room != "r" || n.Status != "ringing" || !reflect.DeepEqual(n.Users, []string{"b"}) {
			t.Fatalf("notice: %+v", n)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no notice")
	}
	// An update that fails sends nothing.
	_ = svc.update(context.Background(), func(st *State) error {
		_, _ = st.Action("r", "b", "accept", time.Now().UnixMilli())
		return ErrState
	})
	select {
	case n := <-sent:
		t.Fatalf("notice for a failed update: %+v", n)
	case <-time.After(200 * time.Millisecond):
	}
}
