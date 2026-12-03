package chat

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

const e2eeLogMarker = "sensitive-e2ee-logging-fixture"

func populateLogFields(t *testing.T, message protoreflect.Message, depth int) int {
	t.Helper()
	if depth > 8 {
		t.Fatal("unexpected recursive protocol fixture")
	}
	valueFor := func(field protoreflect.FieldDescriptor, value protoreflect.Value) (protoreflect.Value, int) {
		switch field.Kind() {
		case protoreflect.StringKind:
			return protoreflect.ValueOfString(e2eeLogMarker), 1
		case protoreflect.BytesKind:
			return protoreflect.ValueOfBytes([]byte(e2eeLogMarker)), 1
		case protoreflect.MessageKind, protoreflect.GroupKind:
			return value, populateLogFields(t, value.Message(), depth+1)
		default:
			return value, 0
		}
	}
	sensitive := 0
	fields := message.Descriptor().Fields()
	for i := 0; i < fields.Len(); i++ {
		field := fields.Get(i)
		switch {
		case field.IsMap():
			items := message.Mutable(field).Map()
			key := field.MapKey().Default().MapKey()
			if field.MapKey().Kind() == protoreflect.StringKind {
				key = protoreflect.ValueOfString(e2eeLogMarker).MapKey()
				sensitive++
			}
			value, count := valueFor(field.MapValue(), items.NewValue())
			items.Set(key, value)
			sensitive += count
		case field.IsList():
			items := message.Mutable(field).List()
			value, count := valueFor(field, items.NewElement())
			items.Append(value)
			sensitive += count
		default:
			value, count := valueFor(field, message.NewField(field))
			message.Set(field, value)
			sensitive += count
		}
	}
	return sensitive
}

// Enumerating the generated registry makes a newly added E2EE request/response
// participate automatically; a hand-picked list can miss reset codes or URLs.
func TestAllGeneratedE2EEMessagesKeepSensitiveFieldsOutOfStringLogs(t *testing.T) {
	seen := 0
	protoregistry.GlobalTypes.RangeMessages(func(kind protoreflect.MessageType) bool {
		if !strings.HasPrefix(string(kind.Descriptor().Name()), "E2EE") {
			return true
		}
		seen++
		t.Run(string(kind.Descriptor().FullName()), func(t *testing.T) {
			message := kind.New()
			populated := populateLogFields(t, message, 0)
			wire, err := proto.Marshal(message.Interface())
			if err != nil {
				t.Fatal("fixture could not be serialized")
			}
			if populated > 0 && !bytes.Contains(wire, []byte(e2eeLogMarker)) {
				t.Fatal("sensitive fixture was not populated")
			}
			unknown := protowire.AppendTag(nil, 32000, protowire.BytesType)
			message.SetUnknown(protowire.AppendBytes(unknown, []byte(e2eeLogMarker)))
			before := proto.Clone(message.Interface())
			for _, text := range []string{fmt.Sprint(message.Interface()), fmt.Sprintf("%+v", message.Interface()), fmt.Sprint(kind.Zero().Interface())} {
				if strings.Contains(text, e2eeLogMarker) || strings.Contains(text, base64.StdEncoding.EncodeToString([]byte(e2eeLogMarker))) {
					t.Fatal("sensitive protocol value appeared in formatted logs")
				}
				if !strings.HasPrefix(text, string(kind.Descriptor().Name())) {
					t.Fatal("message did not use the E2EE formatter")
				}
			}
			logged := captureE2EELog(message.Interface())
			if strings.Contains(logged, e2eeLogMarker) {
				t.Fatal("Zap expanded sensitive protocol fields")
			}
			if !proto.Equal(before, message.Interface()) {
				t.Fatal("logging changed the protocol payload")
			}
		})
		return true
	})
	if seen == 0 {
		t.Fatal("no generated E2EE messages were examined")
	}
}

func captureE2EELog(value any) string {
	var output bytes.Buffer
	core := zapcore.NewCore(zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig()), zapcore.AddSync(&output), zapcore.DebugLevel)
	zap.New(core).Info("E2EE fixture", zap.Any("payload", value))
	return output.String()
}

func TestSensitiveSimplifiedFormatsDoNotLeakReportsOrPairingSecrets(t *testing.T) {
	marker := []byte(e2eeLogMarker)
	messages := []interface{ Format() any }{
		&E2EEReportSubmitReq{Reason: e2eeLogMarker, Envelope: marker},
		&E2EEDevicePairReq{Envelope: marker},
		&E2EEDevicePairSignalReq{Payload: marker},
		&E2EEAccountResetReq{Email: e2eeLogMarker, PhoneNumber: e2eeLogMarker, VerifyCode: e2eeLogMarker, Sealed: marker},
	}
	for _, message := range messages {
		text := captureE2EELog(message.Format())
		if strings.Contains(text, e2eeLogMarker) || strings.Contains(text, base64.StdEncoding.EncodeToString(marker)) {
			t.Fatalf("unsafe simplified format for %T", message)
		}
	}
}
