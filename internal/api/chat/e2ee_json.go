package chat

import "reflect"

// gRPC drops the distinction between nil and empty repeated fields. Restore
// arrays at the HTTP boundary while preserving encoding/json's numeric int64
// and base64 byte representation used by the existing clients.
func e2eeJSONResponse(response any) any {
	normalizeE2EELists(reflect.ValueOf(response))
	return response
}

func normalizeE2EELists(value reflect.Value) {
	switch value.Kind() {
	case reflect.Pointer:
		if !value.IsNil() {
			normalizeE2EELists(value.Elem())
		}
	case reflect.Struct:
		for index := 0; index < value.NumField(); index++ {
			field := value.Field(index)
			if field.CanSet() && value.Type().Field(index).Tag.Get("protobuf") != "" {
				normalizeE2EELists(field)
			}
		}
	case reflect.Slice:
		if value.Type().Elem().Kind() == reflect.Uint8 {
			return
		}
		if value.IsNil() && value.CanSet() {
			value.Set(reflect.MakeSlice(value.Type(), 0, 0))
		}
		for index := 0; index < value.Len(); index++ {
			normalizeE2EELists(value.Index(index))
		}
	}
}
