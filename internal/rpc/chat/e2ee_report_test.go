package chat

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"testing"

	chatdb "github.com/openimsdk/chat/pkg/common/db/table/chat"
	chatpb "github.com/openimsdk/chat/pkg/protocol/chat"
	"google.golang.org/protobuf/proto"
)

// reportVector is one message sealed by group_key.rs (encrypt_message) with group key 0x07*32
// and device seed 0x09*32, in conversation sg_team at version 1 from alice's device d-alice.
var reportVector = struct{ groupKey, dsk, nonce, ciphertext, signature string }{
	"0707070707070707070707070707070707070707070707070707070707070707",
	"fd1724385aa0c75b64fb78cd602fa1d991fdebf76b13c58ed702eac835e9f618",
	"0a28b2c3590a033c9e161374",
	"a8d5464c529b466840dd9fd018bbf4d7afa83634e656c068fc85f9e7dd05e175e72f3d447094f11d422b5d4cdc61a8b9762e3127d718e77bce61e651ca24",
	"b412f3c3c38de8e4251a16770c9a17309a14141f02e484f74ca1579e2a01d283b6ed31c5b292d58cf849107391fadbb8286ab5d7acb7665b1178f0fca4ee2901",
}

func vectorBytes(t *testing.T, value string) []byte {
	t.Helper()
	out, err := hex.DecodeString(value)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func reportEnvelope(t *testing.T, change func(map[string]any)) []byte {
	t.Helper()
	b64 := func(value string) string { return base64.StdEncoding.EncodeToString(vectorBytes(t, value)) }
	envelope := map[string]any{"e2ee": 2, "c": "sg_team", "v": 1, "n": b64(reportVector.nonce), "ct": b64(reportVector.ciphertext), "s": b64(reportVector.signature), "d": "d-alice"}
	if change != nil {
		change(envelope)
	}
	data, err := json.Marshal(envelope)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

type reportDevices struct {
	*groupKeyDevices
	dsk     []byte
	reports []chatdb.E2EEReport
}

func (d *reportDevices) FindDevices(context.Context, []string) ([]chatdb.E2EEDevice, error) {
	// A revoked sender device still proves the messages it signed before revocation.
	return []chatdb.E2EEDevice{{UserID: "alice", DeviceID: "d-alice", DSKPublicKey: d.dsk, Status: chatdb.E2EEDeviceRevoked}}, nil
}

func (d *reportDevices) CheckActiveDevice(ctx context.Context, user, device string) error {
	return d.TouchActiveDevice(ctx, user, device)
}

func (d *reportDevices) PutReport(_ context.Context, report chatdb.E2EEReport) error {
	d.reports = append(d.reports, report)
	return nil
}

type reportCache struct {
	groupKeyCache
	denied bool
	err    error
}

func (c *reportCache) ReserveReport(context.Context, string) (bool, error) {
	return !c.denied, c.err
}

func TestReportOpensTheSignedMessageWithTheAuditKey(t *testing.T) {
	w := newGroupKeyWorld(t, "alice", "bob")
	w.enroll("alice")
	w.enroll("bob")
	if err := w.put("alice", 1, "create", vectorBytes(t, reportVector.groupKey), "alice", "bob"); err != nil {
		t.Fatal(err)
	}
	devices := &reportDevices{groupKeyDevices: w.devices, dsk: vectorBytes(t, reportVector.dsk)}
	limiter := &reportCache{}
	w.srv.e2ee, w.srv.e2eeCache = devices, limiter
	request := &chatpb.E2EEReportSubmitReq{DeviceID: "d-bob", ConversationID: "sg_team", KeyVersion: 1, MessageID: "reported",
		SenderUserID: "alice", SenderDeviceID: "d-alice", Envelope: reportEnvelope(t, nil), Reason: "review"}
	first, err := w.srv.E2EEReportSubmit(userContext("bob"), request)
	if err != nil {
		t.Fatal(err)
	}
	again, err := w.srv.E2EEReportSubmit(userContext("bob"), request)
	if err != nil || first.ReportID != again.ReportID || len(devices.reports) != 2 {
		t.Fatal("unstable retry", err)
	}
	stored := devices.reports[0]
	var payload struct{ ID, X string }
	if stored.Reporter != "bob" || json.Unmarshal(stored.Payload, &payload) != nil || payload.ID != "reported" || payload.X != "hello" {
		t.Fatalf("stored report: reporter=%s payload=%d bytes", stored.Reporter, len(stored.Payload))
	}

	for name, change := range map[string]func(*chatpb.E2EEReportSubmitReq){
		"another sender":  func(r *chatpb.E2EEReportSubmitReq) { r.SenderUserID = "mallory" },
		"another device":  func(r *chatpb.E2EEReportSubmitReq) { r.SenderDeviceID = "d-other" },
		"another message": func(r *chatpb.E2EEReportSubmitReq) { r.MessageID = "different" },
		"another version": func(r *chatpb.E2EEReportSubmitReq) { r.KeyVersion = 2 },
		"blank reason":    func(r *chatpb.E2EEReportSubmitReq) { r.Reason = " " },
		"envelope conversation": func(r *chatpb.E2EEReportSubmitReq) {
			r.Envelope = reportEnvelope(t, func(e map[string]any) { e["c"] = "sg_other" })
		},
		"forged signature": func(r *chatpb.E2EEReportSubmitReq) {
			r.Envelope = reportEnvelope(t, func(e map[string]any) {
				signature := vectorBytes(t, reportVector.signature)
				signature[0] ^= 1
				e["s"] = base64.StdEncoding.EncodeToString(signature)
			})
		},
		"extra field": func(r *chatpb.E2EEReportSubmitReq) {
			r.Envelope = reportEnvelope(t, func(e map[string]any) { e["x"] = "invented" })
		},
	} {
		invalid := proto.Clone(request).(*chatpb.E2EEReportSubmitReq)
		change(invalid)
		if _, err = w.srv.E2EEReportSubmit(userContext("bob"), invalid); err == nil {
			t.Fatalf("%s: invalid report accepted", name)
		}
	}

	w.setMembers("alice")
	if _, err = w.srv.E2EEReportSubmit(userContext("bob"), request); err == nil {
		t.Fatal("a former member reported")
	}
	w.setMembers("alice", "bob")
	limiter.denied = true
	if _, err = w.srv.E2EEReportSubmit(userContext("bob"), request); err == nil {
		t.Fatal("rate limit ignored")
	}
	limiter.denied, limiter.err = false, errors.New("redis unavailable")
	if _, err = w.srv.E2EEReportSubmit(userContext("bob"), request); err == nil {
		t.Fatal("report limiter failed open")
	}
	limiter.err = nil
	w.srv.audit = &e2eeAuditKeyring{}
	if _, err = w.srv.E2EEReportSubmit(userContext("bob"), request); err == nil {
		t.Fatal("opened without the audit key")
	}
	if len(devices.reports) != 2 {
		t.Fatal("an invalid report reached storage")
	}
}
