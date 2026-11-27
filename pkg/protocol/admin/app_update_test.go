package admin

import (
	"encoding/json"
	"testing"
)

// The release script and the app send plain JSON; a2r binds it with encoding/json.
func TestAppUpdateRequestsFromJSON(t *testing.T) {
	var reg RegisterAppUpdateReq
	body := `{"id":"8f2c4e1a-1b2c-4d3e-8f90-123456789abc","kind":"update","channel":"production","platform":"ios","runtimeVersion":"fp1","body":"{}","signature":"sig=\"AA==\"","message":"m","rolloutPercent":30}`
	if err := json.Unmarshal([]byte(body), &reg); err != nil {
		t.Fatal(err)
	}
	if reg.RolloutPercent == nil || reg.RolloutPercent.Value != 30 || reg.RuntimeVersion != "fp1" {
		t.Fatalf("bound wrong: %+v", &reg)
	}
	if err := reg.Check(); err != nil {
		t.Fatal(err)
	}
	reg.RolloutPercent.Value = 101
	if reg.Check() == nil {
		t.Error("rollout 101 accepted")
	}
	reg.RolloutPercent, reg.Platform = nil, "web"
	if reg.Check() == nil {
		t.Error("platform web accepted")
	}

	var rollout SetAppUpdateRolloutReq
	if err := json.Unmarshal([]byte(`{"id":"x","percent":0}`), &rollout); err != nil || rollout.Check() != nil {
		t.Fatalf("percent 0 refused: %v %v", err, rollout.Check())
	}
	if err := json.Unmarshal([]byte(`{"id":"x"}`), &SetAppUpdateRolloutReq{}); err != nil || (&SetAppUpdateRolloutReq{Id: "x"}).Check() == nil {
		t.Error("no percent accepted")
	}

	var launch ReportAppUpdateLaunchReq
	if err := json.Unmarshal([]byte(`{"updateId":"8f2c4e1a-1b2c-4d3e-8f90-123456789abc","deviceId":"d1","status":"failure"}`), &launch); err != nil || launch.Check() != nil {
		t.Fatalf("launch report refused: %v %v", err, launch.Check())
	}
	launch.Status = "crashed"
	if launch.Check() == nil {
		t.Error("unknown outcome accepted")
	}

	var search SearchAppUpdateReq
	if err := json.Unmarshal([]byte(`{"platform":"ios","pagination":{"pageNumber":1,"showNumber":50}}`), &search); err != nil || search.Check() != nil {
		t.Fatalf("search refused: %v %v", err, search.Check())
	}
}
