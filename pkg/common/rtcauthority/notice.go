package rtcauthority

import (
	"context"
	"sort"
	"time"
)

// CallNotice tells the clients of Users (every device of each that is online) that
// a call changed: they ask the authority for it, as they would on their own. Its
// invitation and answer used to travel as chat messages instead, and each counted
// as unread. A group call's notice leaves Users empty: it goes to the group's members.
type CallNotice struct {
	Room    string   `json:"room"`
	Status  string   `json:"status"`
	GroupID string   `json:"groupID,omitempty"`
	Users   []string `json:"-"`
	// A one-to-one call's callee, and whether it was ringing before this change: its devices
	// in the background were told so with a push, which this one replaces.
	Callee string `json:"-"`
	Rang   bool   `json:"-"`
	// Who placed a one-to-one call: the callee's system call screen names them (CallKit).
	Caller string `json:"-"`
}

// statuses is each call's status before an update, to tell what it changed.
func statuses(st *State) map[string]string {
	before := make(map[string]string, len(st.Calls))
	for room, c := range st.Calls {
		if c != nil {
			before[room] = c.Status
		}
	}
	return before
}

// changedCalls lists the notices an update's changes call for:
//   - a one-to-one call ringing: its callee, whose devices ring;
//   - answered: both, so the caller's devices connect and the callee's others stop ringing;
//   - ended in any way: both;
//   - a group call ended: its group, whose invitation cards say so.
//
// A group call starting needs none (its invitation is a message in the group), nor
// does someone joining or leaving one that goes on.
func changedCalls(before map[string]string, st *State) []CallNotice {
	var notices []CallNotice
	for room, c := range st.Calls {
		if c == nil {
			continue
		}
		previous, existed := before[room]
		if existed && previous == c.Status {
			continue
		}
		ended := c.Terminal() && (!existed || previous == "ringing" || previous == "accepted")
		switch {
		case c.GroupID != "":
			if ended {
				notices = append(notices, CallNotice{Room: room, Status: c.Status, GroupID: c.GroupID})
			}
		case c.Callee == "":
		case c.Status == "ringing" && !existed:
			notices = append(notices, CallNotice{Room: room, Status: c.Status, Users: []string{c.Callee}, Callee: c.Callee, Caller: c.Caller})
		case c.Status == "accepted" || ended:
			notices = append(notices, CallNotice{Room: room, Status: c.Status, Users: []string{c.Caller, c.Callee},
				Callee: c.Callee, Caller: c.Caller, Rang: existed && previous == "ringing"})
		}
	}
	sort.Slice(notices, func(i, j int) bool { return notices[i].Room < notices[j].Room })
	return notices
}

// notify sends an update's notices once it has committed, without holding up the
// request that made it. A notice that fails is not tried again: clients still check
// their call every few seconds and list their calls when they come back.
func (s *Service) notify(ctx context.Context, notices []CallNotice) {
	if s.Notify == nil || len(notices) == 0 {
		return
	}
	ctx = context.WithoutCancel(ctx)
	go func() {
		for _, n := range notices {
			sendCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			_ = s.Notify(sendCtx, n)
			cancel()
		}
	}()
}
