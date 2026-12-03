package chat

import (
	"fmt"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"
)

func TestE2EEStringDoesNotExpandSensitiveProtocolFields(t *testing.T) {
	marker := []byte("private-ciphertext-marker")
	messages := []proto.Message{
		&E2EEReportSubmitReq{Envelope: marker, Reason: "private-reason"},
		&E2EEDevicePairReq{Envelope: marker},
		&E2EEKeyAccountSetReq{Sealed: marker},
		&E2EEKeyGroupPutReq{AuditWrap: marker},
	}
	for _, message := range messages {
		text := fmt.Sprint(message)
		if strings.Contains(text, "private") || !strings.Contains(text, "E2EE") {
			t.Fatalf("unsafe formatting for %T", message)
		}
	}
	if !strings.Contains(fmt.Sprint(messages[1]), "envelopeBytes:25") {
		t.Fatal("missing redacted length")
	}
}
