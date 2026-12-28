package database

import (
	"context"
	"testing"

	admindb "github.com/openimsdk/chat/pkg/common/db/table/admin"
	chatdb "github.com/openimsdk/chat/pkg/common/db/table/chat"
	"github.com/openimsdk/chat/pkg/common/password"
)

// Every way a password reaches the models stores only password.Hash of what was sent.

type adminRows struct {
	admindb.AdminInterface
	written []string
}

func (a *adminRows) Create(_ context.Context, admins []*admindb.Admin) error {
	for _, admin := range admins {
		a.written = append(a.written, admin.Password)
	}
	return nil
}

func (a *adminRows) Update(_ context.Context, _ string, update map[string]any) error {
	if p, ok := update["password"].(string); ok {
		a.written = append(a.written, p)
	}
	return nil
}

func (a *adminRows) ChangePassword(_ context.Context, _ string, p string) error {
	a.written = append(a.written, p)
	return nil
}

type accountRows struct {
	chatdb.AccountInterface
	written []string
}

func (a *accountRows) Create(_ context.Context, accounts ...*chatdb.Account) error {
	for _, account := range accounts {
		a.written = append(a.written, account.Password)
	}
	return nil
}

func (a *accountRows) UpdatePassword(_ context.Context, _ string, p string) error {
	a.written = append(a.written, p)
	return nil
}

type registerRows struct{ chatdb.RegisterInterface }

func (registerRows) Create(context.Context, ...*chatdb.Register) error { return nil }

type attributeRows struct{ chatdb.AttributeInterface }

func (attributeRows) Create(context.Context, ...*chatdb.Attribute) error { return nil }

type credentialRows struct{ chatdb.CredentialInterface }

func (credentialRows) Create(context.Context, ...*chatdb.Credential) error { return nil }

type verifyCodeRows struct{ chatdb.VerifyCodeInterface }

func (verifyCodeRows) Delete(context.Context, string) error { return nil }

type inlineTx struct{}

func (inlineTx) Transaction(ctx context.Context, fn func(context.Context) error) error {
	return fn(ctx)
}

func checkHashed(t *testing.T, written []string, sent string, want int) {
	t.Helper()
	if len(written) != want {
		t.Fatalf("%d passwords written; want %d", len(written), want)
	}
	for _, stored := range written {
		if !password.Verify(stored, sent) {
			t.Fatalf("stored %q is not the hash of what was sent", stored)
		}
	}
}

func TestAdminPasswordsAreStoredHashed(t *testing.T) {
	rows := &adminRows{}
	db := &AdminDatabase{admin: rows}
	ctx := context.Background()
	sent := &admindb.Admin{Account: "a", Password: "sent"}
	if err := db.AddAdminAccount(ctx, []*admindb.Admin{sent}); err != nil {
		t.Fatal(err)
	}
	if sent.Password != "sent" {
		t.Fatal("the caller's admin was changed")
	}
	update := map[string]any{"password": "sent", "nickname": "n"}
	if err := db.UpdateAdmin(ctx, "a", update); err != nil {
		t.Fatal(err)
	}
	if update["password"] != "sent" {
		t.Fatal("the caller's map was changed")
	}
	if err := db.ChangePassword(ctx, "a", "sent"); err != nil {
		t.Fatal(err)
	}
	checkHashed(t, rows.written, "sent", 3)
	if err := db.UpdateAdmin(ctx, "a", map[string]any{"password": 7}); err == nil {
		t.Fatal("a password that is not a string was written")
	}
	if err := db.UpdateAdmin(ctx, "a", map[string]any{"password": ""}); err == nil {
		t.Fatal("an empty password was written")
	}
}

func TestUserPasswordsAreStoredHashed(t *testing.T) {
	rows := &accountRows{}
	db := &ChatDatabase{tx: inlineTx{}, account: rows, register: registerRows{}, attribute: attributeRows{}, credential: credentialRows{}, verifyCode: verifyCodeRows{}}
	ctx := context.Background()
	sent := &chatdb.Account{UserID: "u", Password: "sent"}
	if err := db.RegisterUser(ctx, &chatdb.Register{}, sent, &chatdb.Attribute{}, nil); err != nil {
		t.Fatal(err)
	}
	if sent.Password != "sent" {
		t.Fatal("the caller's account was changed")
	}
	if err := db.UpdatePassword(ctx, "u", "sent"); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdatePasswordAndDeleteVerifyCode(ctx, "u", "sent", "code-id"); err != nil {
		t.Fatal(err)
	}
	checkHashed(t, rows.written, "sent", 3)
	// An account signed up by code alone has no password.
	if err := db.RegisterUser(ctx, &chatdb.Register{}, &chatdb.Account{UserID: "v"}, &chatdb.Attribute{}, nil); err != nil {
		t.Fatal(err)
	}
	if last := rows.written[len(rows.written)-1]; last != "" {
		t.Fatalf("an account without a password stored %q", last)
	}
	if err := db.UpdatePassword(ctx, "u", ""); err == nil {
		t.Fatal("an empty password was written")
	}
}
