package chat

import (
	"bytes"
	"crypto/ecdh"
	"encoding/hex"
	"testing"
)

// Vectors pinned in the client's Rust tests (group_key_tests.rs, keys_api.rs).
const (
	sealVectorRecipient = "7b4e909bbe7ffe44c465a220037d608ee35897d31ef972f07f74892cb0f73f13"
	sealVectorInfo      = "78696d2f67726f75702d6b65792f76320000000973675f766563746f72000000080000000000000001000000056175646974000000080000000000000001"
	sealVectorSealed    = "0faa684ed28867b97f4a6a2dee5df8ce974e76b7018e3f22a1c4cf2678570f20df671a1c397f1c6d0507db677e7a97dfcb830db0292141b7f1b51aa2fca5eed09e79151ceb33e8010f34d01834818cf9"
	aekVectorSSK        = "c6822637c7d310ec57627be00ba259d253749f4aaf644470cffbe53a35f73242"
	aekVectorPublic     = "219e4d800da968d2a5fcb009c784f4746c7138edb9ee4844b739e830b05cf424"
	aekVectorSignature  = "b502fac597b0d2ec72b686a94728e48d2f6a9c3c9ea7c15cce55c2e22a25d1e976b6f177990c072f178761fd4d641c344f98e00a75c15ca023519b7045ad3303"
)

func mustHex(t *testing.T, value string) []byte {
	t.Helper()
	out, err := hex.DecodeString(value)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestSealMatchesTheClientVector(t *testing.T) {
	secret, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{0x11}, 32))
	if err != nil {
		t.Fatal(err)
	}
	if got := hex.EncodeToString(secret.PublicKey().Bytes()); got != sealVectorRecipient {
		t.Fatalf("recipient %s", got)
	}
	info, err := e2eeWrapInfo("sg_vector", 1, "audit", 1)
	if err != nil || hex.EncodeToString(info) != sealVectorInfo {
		t.Fatalf("info %x %v", info, err)
	}
	ephemeral, _ := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{0x22}, 32))
	sealed, err := sealE2EEWith(ephemeral, secret.PublicKey().Bytes(), info, bytes.Repeat([]byte{0x33}, 32))
	if err != nil || hex.EncodeToString(sealed) != sealVectorSealed {
		t.Fatalf("sealed %x %v", sealed, err)
	}
	opened, err := openE2EE(secret, info, mustHex(t, sealVectorSealed))
	if err != nil || !bytes.Equal(opened, bytes.Repeat([]byte{0x33}, 32)) {
		t.Fatalf("opened %x %v", opened, err)
	}
	other, _ := e2eeWrapInfo("sg_vector", 2, "audit", 1)
	if _, err := openE2EE(secret, other, sealed); err == nil {
		t.Fatal("opened under another context")
	}
	for i := range sealed {
		tampered := bytes.Clone(sealed)
		tampered[i] ^= 1
		if _, err := openE2EE(secret, info, tampered); err == nil {
			t.Fatalf("opened with byte %d changed", i)
		}
	}
	if _, err := sealE2EE(make([]byte, 32), info, []byte("x")); err == nil {
		t.Fatal("sealed to a low-order key")
	}
}

func TestAEKSignatureMatchesTheClientVector(t *testing.T) {
	ssk, public, signature := mustHex(t, aekVectorSSK), mustHex(t, aekVectorPublic), mustHex(t, aekVectorSignature)
	if !verifyE2EEAEK(ssk, "alice", 3, public, signature) {
		t.Fatal("rejected the client signature")
	}
	if verifyE2EEAEK(ssk, "bob", 3, public, signature) || verifyE2EEAEK(ssk, "alice", 4, public, signature) {
		t.Fatal("accepted a signature for another user or version")
	}
}

func TestWrapInfoRejectsShiftedOrEmptyFields(t *testing.T) {
	a, _ := e2eeWrapInfo("ab", 1, "c", 1)
	b, _ := e2eeWrapInfo("a", 1, "bc", 1)
	if bytes.Equal(a, b) {
		t.Fatal("field boundaries collide")
	}
	if _, err := e2eeWrapInfo("", 1, "a", 1); err == nil {
		t.Fatal("accepted an empty conversation")
	}
	if _, err := e2eeWrapInfo("a", 0, "a", 1); err == nil {
		t.Fatal("accepted version 0")
	}
}
