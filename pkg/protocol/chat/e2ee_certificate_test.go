package chat

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"testing"
)

func TestE2EEDeviceCertificateBindsAccountDeviceAndBothPublicKeys(t *testing.T) {
	ssk := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{9}, 32))
	dsk := bytes.Repeat([]byte{1}, 32)
	enc := bytes.Repeat([]byte{2}, 32)
	issuedAt := int64(1767225600000)
	body, err := E2EEDeviceCertificateBody("用户", "device", dsk, enc, issuedAt)
	if err != nil {
		t.Fatal(err)
	}
	cert := append(body, ed25519.Sign(ssk, body)...)
	if got := fmt.Sprintf("%x", sha256.Sum256(cert)); got != "2e4e157f6c9a34953d6920f918a529fc93db36972c4d25d53f88db156a1d0e8d" {
		t.Fatalf("device certificate fixture changed: %s", got)
	}
	public := ssk.Public().(ed25519.PublicKey)
	if err := VerifyE2EEDeviceCertificate(public, cert, "用户", "device", dsk, enc, issuedAt); err != nil {
		t.Fatal(err)
	}
	otherKey := bytes.Repeat([]byte{3}, 32)
	for _, err := range []error{
		VerifyE2EEDeviceCertificate(public, cert, "other", "device", dsk, enc, issuedAt),
		VerifyE2EEDeviceCertificate(public, cert, "用户", "other", dsk, enc, issuedAt),
		VerifyE2EEDeviceCertificate(public, cert, "用户", "device", otherKey, enc, issuedAt),
		VerifyE2EEDeviceCertificate(public, cert, "用户", "device", dsk, otherKey, issuedAt),
		VerifyE2EEDeviceCertificate(public, cert, "用户", "device", dsk, enc, issuedAt+1),
		VerifyE2EEDeviceCertificate(otherKey, cert, "用户", "device", dsk, enc, issuedAt),
		VerifyE2EEDeviceCertificate(public, cert[:len(cert)-1], "用户", "device", dsk, enc, issuedAt),
	} {
		if err == nil {
			t.Fatal("invalid certificate accepted")
		}
	}
}

func TestE2EERevocationBindsTimeAndCannotUseDeviceCertificateSignature(t *testing.T) {
	ssk := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{7}, 32))
	public := ssk.Public().(ed25519.PublicKey)
	createdAt := int64(1767225600000)
	revocation := appendE2EEIdentity(nil, e2eeRevocationV1, "owner", "device")
	revocation = binary.BigEndian.AppendUint64(revocation, uint64(createdAt))
	signature := ed25519.Sign(ssk, revocation)
	if err := VerifyE2EERevocation(public, signature, "owner", "device", createdAt); err != nil {
		t.Fatal(err)
	}
	if err := VerifyE2EERevocation(public, signature, "owner", "device", createdAt+1); err == nil {
		t.Fatal("revocation with altered time accepted")
	}
	certBody, err := E2EEDeviceCertificateBody("owner", "device", make([]byte, 32), make([]byte, 32), createdAt)
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyE2EERevocation(public, ed25519.Sign(ssk, certBody), "owner", "device", createdAt); err == nil {
		t.Fatal("certificate signature accepted as a revocation")
	}
}
