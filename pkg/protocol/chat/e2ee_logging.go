package chat

import (
	"fmt"
	"strings"

	"google.golang.org/protobuf/reflect/protoreflect"
)

// Generated E2EE String methods call this after protoc. Never expand nested
// protocol objects or binary/string contents in non-simplified diagnostic logs.
func e2eeLogString(message protoreflect.Message) string {
	name := string(message.Descriptor().Name())
	if !message.IsValid() {
		return name + "<nil>"
	}
	fields := message.Descriptor().Fields()
	parts := make([]string, 0, fields.Len())
	for index := 0; index < fields.Len(); index++ {
		field := fields.Get(index)
		value := message.Get(field)
		key := string(field.Name())
		switch {
		case field.IsMap():
			parts = append(parts, fmt.Sprintf("%sCount:%d", key, value.Map().Len()))
		case field.IsList():
			parts = append(parts, fmt.Sprintf("%sCount:%d", key, value.List().Len()))
		case field.Kind() == protoreflect.BytesKind:
			parts = append(parts, fmt.Sprintf("%sBytes:%d", key, len(value.Bytes())))
		case field.Kind() == protoreflect.StringKind:
			parts = append(parts, fmt.Sprintf("%sBytes:%d", key, len(value.String())))
		case field.Kind() == protoreflect.MessageKind:
			parts = append(parts, fmt.Sprintf("%sPresent:%t", key, message.Has(field)))
		default:
			parts = append(parts, fmt.Sprintf("%s:%v", key, value.Interface()))
		}
	}
	return name + "{" + strings.Join(parts, ",") + "}"
}
