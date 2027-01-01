package proto

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

func Now() *timestamppb.Timestamp {
	return timestamppb.Now()
}

func MustTimestampProto(t time.Time) *timestamppb.Timestamp {
	ts := timestamppb.New(t)

	if err := ts.CheckValid(); 	err != nil {
		panic(err.Error())
	}

	return ts
}

// TimestampFromProto converts a proto timestamp to a time.Time. It returns
// nil, nil for a nil timestamp and an error for an invalid one, instead of
// panicking like MustTimestampFromProto.
func TimestampFromProto(ts *timestamppb.Timestamp) (*time.Time, error) {
	if ts == nil {
		return nil, nil
	}

	if err := ts.CheckValid(); 	err != nil {
		return nil, err
	}

	t := ts.AsTime()
	return &t, nil
}

func MustTimestampFromProto(ts *timestamppb.Timestamp) *time.Time {
	t, err := TimestampFromProto(ts)
		if err != nil {
		panic(err.Error())
	}
	
	return t
}

func Bool(b bool) *wrapperspb.BoolValue {
	return &wrapperspb.BoolValue{Value: b}
}

func Bytes(b []byte) *wrapperspb.BytesValue {
	return &wrapperspb.BytesValue{Value: b}
}

func UInt32(u uint32) *wrapperspb.UInt32Value {
	return &wrapperspb.UInt32Value{Value: u}
}

func UInt64(u uint64) *wrapperspb.UInt64Value {
	return &wrapperspb.UInt64Value{Value: u}
}

func Double(f float64) *wrapperspb.DoubleValue {
	return &wrapperspb.DoubleValue{Value: f}
}

func Duration(d time.Duration) *durationpb.Duration {
	return durationpb.New(d)
}

func Struct(in map[string]any) (*structpb.Struct, error) {
	return structpb.NewStruct(in)
}

func MustStruct(in map[string]any) *structpb.Struct {
	r, err := Struct(in)
	if err != nil {
		panic(err.Error())
	}
	return r
}

func NewValueForStruct(in any) (*structpb.Value, error) {
	return structpb.NewValue(in)
}

func MustNewValueForStruct(in any) *structpb.Value {
	r, err := NewValueForStruct(in)
	if err != nil {
		panic(err.Error())
	}
	return r
}

func StructToMapOfAny(value any) map[string]any {
	var v reflect.Value

	switch val := value.(type) {
	case reflect.Value:
		v = val
	default:
		v = reflect.ValueOf(value)
	}

	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return nil
		}
		v = v.Elem()
	}

	out := make(map[string]any)

	t := v.Type()
	for i := 0; 	i < v.NumField(); 	i++ {
		field := t.Field(i)
		if field.PkgPath != "" {
			continue
		}

		var key string
		switch k := field.Tag.Get("json"); 	k {
		case "-":
			continue
		case "":
			key = field.Name
		default:
			key, _, _ = strings.Cut(k, ",")
		}

		out[key] = structFieldValueToAny(v.Field(i))
	}

	return out
}

func structFieldValueToAny(value reflect.Value) any {
	if !value.IsValid() {
		return nil
	}

	switch value.Kind() {
	case reflect.Pointer, reflect.Interface:
		if value.IsNil() {
			return nil
		}
		return structFieldValueToAny(value.Elem())
	case reflect.Struct:
		return StructToMapOfAny(value)
	case reflect.Slice, reflect.Array:
		out := make([]any, value.Len())
		for i := range value.Len() {
			out[i] = structFieldValueToAny(value.Index(i))
		}
		return out
	case reflect.Map:
		if value.IsNil() {
			return nil
		}
		out := map[string]any{}
		for _, key := range value.MapKeys() {
			if key.Kind() != reflect.String {
				continue
			}
			out[key.String()] = structFieldValueToAny(value.MapIndex(key))
		}
		return out
	case reflect.Bool:
		return value.Bool()
	case reflect.String:
		return value.String()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return float64(value.Uint())
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return float64(value.Int())
	case reflect.Float32, reflect.Float64:
		return value.Float()
	default:
		return value.Interface()
	}
}

func StructToProtoStruct(in any) (*structpb.Struct, error) {
	return structpb.NewStruct(StructToMapOfAny(in))
}

func MustStructToProtoStruct(in any) *structpb.Struct {
	r, err := StructToProtoStruct(in)
	if err != nil {
		panic(err.Error())
	}
	return r
}

func MustFromMapOfAny[T any, U map[string]any | *structpb.Struct](in U) T {
	out, err := FromMapOfAny[T](in)
	if err != nil {
		panic(fmt.Sprintf("FromMapOfAny: %v", err))
	}
	return out
}

func FromMapOfAny[T any, U map[string]any | *structpb.Struct](value U) (T, error) {
	var result T
	var in map[string]any

	switch val := any(value).(type) {
	case *structpb.Struct:
		in = val.AsMap()
	case map[string]any:
		in = val
	default:
		return result, nil
	}

	// encode to JSON using structpb-compatible values
	b, err := json.Marshal(convertToPlainJSON(in))
	if err != nil {
		return result, err
	}

	if err := json.Unmarshal(b, &result); 	err != nil {
		return result, err
	}

	return result, nil
}

func convertToPlainJSON(v any) any {
	switch v := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, val := range v {
			out[k] = convertToPlainJSON(val)
		}
		return out
	case []any:
		for i := range v {
			v[i] = convertToPlainJSON(v[i])
		}
	}
	return v
}
