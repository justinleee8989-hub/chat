package chat

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	chatdb "github.com/openimsdk/chat/pkg/common/db/table/chat"
)

func TestResetVerificationBindsOnePlanAcrossConcurrencyAndRestart(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	db := e2eeTestDatabase(t, ctx)
	store, err := NewVerifyCode(db)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	challenge := &chatdb.VerifyCode{Account: "fixture@example.test", Code: "123456", Duration: 300, CreateTime: now.Add(-time.Second), UsedFor: 4}
	if err := store.Add(ctx, []*chatdb.VerifyCode{challenge}); err != nil {
		t.Fatal(err)
	}
	// The purpose a code was requested for survives the round trip: the reset accepts only its own.
	if last, err := store.TakeLast(ctx, challenge.Account); err != nil || last.UsedFor != 4 {
		t.Fatal("code purpose lost", err)
	}
	var winners atomic.Int32
	var winner string
	var mu sync.Mutex
	var workers sync.WaitGroup
	for i := 0; i < 100; i++ {
		workers.Add(1)
		go func(i int) {
			defer workers.Done()
			operation := fmt.Sprintf("xim-e2ee-reset-v1:%064x", i)
			ok, err := store.ConsumeForOperation(ctx, challenge.ID, challenge.Account, challenge.Code, operation, 5, now)
			if err != nil {
				t.Error(err)
			}
			if ok {
				winners.Add(1)
				mu.Lock()
				winner = operation
				mu.Unlock()
			}
		}(i)
	}
	workers.Wait()
	if winners.Load() != 1 {
		t.Fatalf("authorized %d plans", winners.Load())
	}
	reopened, err := NewVerifyCode(db)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := reopened.ConsumeForOperation(ctx, challenge.ID, challenge.Account, challenge.Code, winner, 5, now.Add(time.Hour)); err != nil || !ok {
		t.Fatalf("exact crash retry: %v %v", ok, err)
	}
	if ok, _ := reopened.TryAcceptCode(ctx, challenge.ID, challenge.Code, 5, "another-login"); ok {
		t.Fatal("consumed reset challenge reused by ordinary verification")
	}
	saved, err := reopened.TakeLast(ctx, challenge.Account)
	if err != nil || !saved.Used || saved.ConsumedOperation != winner {
		t.Fatalf("missing durable binding: %v", err)
	}
	for _, input := range []struct{ account, code string }{{"other@example.test", challenge.Code}, {challenge.Account, "654321"}} {
		if ok, _ := reopened.ConsumeForOperation(ctx, challenge.ID, input.account, input.code, winner, 5, now); ok {
			t.Fatal("incorrect credential reused bound proof")
		}
	}
}

func TestResetVerificationRefusesExpiredFutureAndExhaustedChallenges(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	store, err := NewVerifyCode(e2eeTestDatabase(t, ctx))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	operation := fmt.Sprintf("xim-e2ee-reset-v1:%064x", 1)
	for _, test := range []struct {
		name    string
		created time.Time
		count   int
		used    bool
	}{
		{"expired", now.Add(-time.Minute), 0, false}, {"future", now.Add(time.Second), 0, false},
		{"exhausted", now.Add(-time.Second), 5, false}, {"used", now.Add(-time.Second), 0, true},
	} {
		challenge := &chatdb.VerifyCode{Account: test.name, Code: "123456", Duration: 60, Count: test.count, Used: test.used, CreateTime: test.created}
		if err := store.Add(ctx, []*chatdb.VerifyCode{challenge}); err != nil {
			t.Fatal(err)
		}
		if ok, err := store.ConsumeForOperation(ctx, challenge.ID, challenge.Account, challenge.Code, operation, 5, now); err != nil || ok {
			t.Fatalf("%s: %v %v", test.name, ok, err)
		}
	}
}
