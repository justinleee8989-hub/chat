package chat

import (
	"encoding/binary"
	"strings"
	"testing"
)

func TestPairingEnvelopeValidation(t *testing.T) {
	valid := func() *E2EEDevicePairReq {
		envelope := make([]byte, 128)
		binary.BigEndian.PutUint64(envelope, 3)
		return &E2EEDevicePairReq{DeviceID: "phone", RecipientDeviceID: "laptop", RequestID: strings.Repeat("ab", 32), Envelope: envelope, KeyVersion: 3}
	}
	if err := valid().Check(); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*E2EEDevicePairReq){
		func(r *E2EEDevicePairReq) { r.RecipientDeviceID = r.DeviceID },
		func(r *E2EEDevicePairReq) { r.KeyVersion = 2 },
		func(r *E2EEDevicePairReq) { r.Envelope = r.Envelope[:7] },
		func(r *E2EEDevicePairReq) { r.Envelope = make([]byte, 4097) },
		func(r *E2EEDevicePairReq) { r.RequestID = strings.Repeat("AB", 32) },
		func(r *E2EEDevicePairReq) { r.RequestID = "nonce" },
	} {
		req := valid()
		change(req)
		if err := req.Check(); err == nil {
			t.Fatal("accepted malformed pairing")
		}
	}
	value := valid().Format().(map[string]any)
	if _, ok := value["envelope"]; ok {
		t.Fatal("ciphertext leaked through Format")
	}
}
