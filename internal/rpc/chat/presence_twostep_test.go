package chat

import (
	"fmt"
	"strings"
	"testing"
)

func TestTrustedDevicesKeepsNewestAndNoRepeats(t *testing.T) {
	var devices []string
	for i := 0; i < twoStepMaxDevices+5; i++ {
		devices = trustedDevices(devices, fmt.Sprintf("d%d", i))
	}
	devices = trustedDevices(devices, "d10")
	if len(devices) != twoStepMaxDevices || devices[len(devices)-1] != "d10" || trusts(devices, "d0") || !trusts(devices, "d24") {
		t.Fatalf("devices = %v", devices)
	}
	if trusts(devices, "") {
		t.Fatal("an empty device ID is never trusted")
	}
}

func TestCheckTwoStepPassword(t *testing.T) {
	md5 := strings.Repeat("a", 32)
	if checkTwoStepPassword(md5, "猫的名字") != nil {
		t.Fatal("valid refused")
	}
	if checkTwoStepPassword("plain", "") == nil {
		t.Fatal("non-md5 accepted")
	}
	if checkTwoStepPassword(md5, strings.Repeat("长", 33)) == nil {
		t.Fatal("long hint accepted")
	}
}
