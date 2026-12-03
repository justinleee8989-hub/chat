package database

import (
	"context"
	"errors"
	"time"

	chatdb "github.com/openimsdk/chat/pkg/common/db/table/chat"
	"github.com/openimsdk/chat/pkg/eerrs"
	"github.com/openimsdk/tools/errs"
)

func mutationOutcome(state chatdb.E2EEAccountMutationState, id string) (bool, error) {
	for _, done := range state.Completed {
		if done == id {
			return true, nil
		}
	}
	for _, rejected := range state.Rejected {
		if rejected.ID != id {
			continue
		}
		switch rejected.Code {
		case eerrs.ErrDeviceLimit.Code():
			return true, eerrs.ErrDeviceLimit
		case eerrs.ErrDeviceRevoked.Code():
			return true, eerrs.ErrDeviceRevoked
		default:
			return true, errs.ErrArgs.WrapMsg("account write rejected")
		}
	}
	return false, nil
}

func (d *e2eeDatabase) RunAccountMutation(ctx context.Context, userID string, mutation chatdb.E2EEAccountMutation) error {
	for attempt := 0; attempt < 5; attempt++ {
		if err := d.RecoverAccountMutations(ctx, userID); err != nil {
			return err
		}
		state, err := d.E2EEAccountStore.TakeAccountMutation(ctx, userID)
		if err != nil {
			return err
		}
		if done, err := mutationOutcome(state, mutation.ID); done {
			return err
		}
		started, err := d.E2EEAccountStore.BeginAccountMutation(ctx, userID, mutation)
		if err != nil {
			return err
		}
		if started {
			if err := d.RecoverAccountMutations(ctx, userID); err != nil {
				return err
			}
			state, err := d.E2EEAccountStore.TakeAccountMutation(ctx, userID)
			if err != nil {
				return err
			}
			if done, err := mutationOutcome(state, mutation.ID); done {
				return err
			}
		}
		snapshot, err := d.E2EEAccountStore.TakeAccountSnapshot(ctx, userID)
		if err != nil {
			return err
		}
		if snapshot.Revision != mutation.ExpectedRevision || snapshot.BackupKeyVersion != mutation.ExpectedVersion {
			return eerrs.ErrKeyVersionStale
		}
		timer := time.NewTimer(time.Duration(10<<attempt) * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	return eerrs.ErrRetryLater
}

func (d *e2eeDatabase) RecoverAccountMutations(ctx context.Context, userID string) error {
	for step := 0; step < 16; step++ {
		state, err := d.E2EEAccountStore.TakeAccountMutation(ctx, userID)
		if err != nil {
			return err
		}
		if len(state.Pending) == 0 {
			return nil
		}
		if len(state.Pending) != 1 {
			return errs.ErrArgs.WrapMsg("invalid pending account mutation count")
		}
		mutation := state.Pending[0]
		err = d.applyAccountMutation(ctx, userID, mutation)
		if err != nil {
			latest, lookupErr := d.E2EEAccountStore.TakeAccountMutation(ctx, userID)
			if lookupErr != nil {
				return lookupErr
			}
			if done, _ := mutationOutcome(latest, mutation.ID); done {
				continue
			}
			var code errs.CodeError
			if mutation.Kind == chatdb.E2EEMutationRegister && errors.As(err, &code) &&
				(code.Code() == eerrs.ErrDeviceLimit.Code() || code.Code() == eerrs.ErrDeviceRevoked.Code() || code.Code() == errs.ErrArgs.Code()) {
				if err := d.E2EEAccountStore.RejectAccountMutation(ctx, userID, mutation.ID, code.Code()); err != nil {
					return err
				}
				continue
			}
			return err
		}
		if err := d.E2EEAccountStore.CompleteAccountMutation(ctx, userID, mutation.ID); err != nil {
			return err
		}
	}
	return eerrs.ErrRetryLater
}

func (d *e2eeDatabase) applyAccountMutation(ctx context.Context, userID string, mutation chatdb.E2EEAccountMutation) error {
	switch mutation.Kind {
	case chatdb.E2EEMutationRegister:
		if len(mutation.Registrations) != 1 {
			return errs.ErrArgs.WrapMsg("invalid pending registration")
		}
		item := mutation.Registrations[0]
		return d.E2EEDeviceAuthority.RegisterDevice(ctx, chatdb.E2EEDevice{
			UserID: userID, DeviceID: item.DeviceID, DSKPublicKey: item.DSKPublicKey, EncryptionPublicKey: item.EncryptionPublicKey,
			Certificate: item.Certificate, Platform: item.Platform, CreatedAt: item.CreatedAt, UpdatedAt: item.UpdatedAt, KeyVersion: mutation.ExpectedVersion,
		})
	case chatdb.E2EEMutationRevoke:
		if len(mutation.Revocations) != 1 {
			return errs.ErrArgs.WrapMsg("invalid pending revocation")
		}
		return d.E2EEDeviceAuthority.RevokeDevice(ctx, mutation.Revocations[0])
	case chatdb.E2EEMutationReset:
		if mutation.Reset == nil {
			return errs.ErrArgs.WrapMsg("invalid pending reset")
		}
		// No signed record: the old signing key is lost. Until the journal completes, every access
		// check recovers this entry first, so the status write alone revokes the devices.
		return d.E2EEDeviceAuthority.MarkDevicesRevoked(ctx, userID, mutation.Reset.DeviceIDs)
	default:
		return errs.ErrArgs.WrapMsg("invalid account mutation kind")
	}
}

// Security reads complete durable writes before exposing a mixed certificate/key
// version. Recovery calls the embedded stores directly, never these wrappers.
func (d *e2eeDatabase) CheckActiveDevice(ctx context.Context, userID, deviceID string) error {
	if err := d.RecoverAccountMutations(ctx, userID); err != nil {
		return err
	}
	return d.E2EEDeviceAuthority.CheckActiveDevice(ctx, userID, deviceID)
}
func (d *e2eeDatabase) TakeAccountState(ctx context.Context, userID string) (chatdb.E2EEAccount, error) {
	if err := d.RecoverAccountMutations(ctx, userID); err != nil {
		return chatdb.E2EEAccount{}, err
	}
	return d.E2EEAccountStore.TakeAccountState(ctx, userID)
}
func (d *e2eeDatabase) FindPublicAccounts(ctx context.Context, users []string) ([]chatdb.E2EEAccount, error) {
	accounts, err := d.E2EEAccountStore.FindPublicAccounts(ctx, users)
	if err != nil {
		return nil, err
	}
	for _, account := range accounts {
		if err := d.RecoverAccountMutations(ctx, account.UserID); err != nil {
			return nil, err
		}
	}
	return d.E2EEAccountStore.FindPublicAccounts(ctx, users)
}

func (d *e2eeDatabase) TouchActiveDevice(ctx context.Context, userID, deviceID string) error {
	if err := d.RecoverAccountMutations(ctx, userID); err != nil {
		return err
	}
	return d.E2EEDeviceAuthority.TouchActiveDevice(ctx, userID, deviceID)
}
