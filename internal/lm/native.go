// Generic support for generated public record facades.
package lm

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"time"
)

// Ptr distinguishes an explicit zero/false/empty value from an absent field.
func Ptr[T any](value T) *T { return &value }

// Number constructs an integer for native fields; json.Number also retains arbitrary precision.
func Number(value int64) json.Number { return json.Number(strconv.FormatInt(value, 10)) }

func normalizeRecord(value any, normalize func(any) map[string]any) (result map[string]any, err error) {
	if err = strictJSON(value); err != nil {
		return nil, err
	}
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(*ValidationError); ok {
				err = e
			} else {
				panic(r)
			}
		}
	}()
	return normalize(value), nil
}

type nativeRecord interface {
	nativeInput() any
	nativeUnions() []string
}
type nativeVariant struct {
	tag   string
	value any
}

// The generated union inventory translates native type selectors to tags.
func nativeSelectorTags[T any](variants []nativeVariant) []string {
	target := reflect.TypeOf((*T)(nil)).Elem()
	tags := []string{}
	for _, variant := range variants {
		typ := reflect.TypeOf(variant.value)
		if typ.AssignableTo(target) || reflect.PointerTo(typ).AssignableTo(target) {
			tags = append(tags, variant.tag)
		}
	}
	return tags
}

func nativeSelected[T any](value any) (out T, err error) {
	if selected, ok := value.(T); ok {
		return selected, nil
	}
	reflected := reflect.ValueOf(value)
	if reflected.IsValid() && reflected.Kind() == reflect.Ptr && !reflected.IsNil() {
		if selected, ok := reflected.Elem().Interface().(T); ok {
			return selected, nil
		}
	}
	return out, &ValidationError{"TypeError", "incompatible native selection"}
}

type nativeVisit struct {
	kind    reflect.Kind
	pointer uintptr
}

func nativeJSONInput(value any, active map[nativeVisit]bool) (any, error) {
	if value == nil {
		return nil, nil
	}
	// Binary/opaque JSON carry their standard encoding, not a JSON number array.
	switch value.(type) {
	case json.RawMessage:
		return value, nil
	case json.Number:
		return value, nil
	case []byte, time.Time:
		wire, err := json.Marshal(value)
		return json.RawMessage(wire), err
	}
	v := reflect.ValueOf(value)
	switch v.Kind() {
	case reflect.String:
		return v.String(), nil
	case reflect.Bool:
		return v.Bool(), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return v.Int(), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return json.Number(strconv.FormatUint(v.Uint(), 10)), nil
	case reflect.Float32, reflect.Float64:
		return v.Float(), nil
	case reflect.Ptr, reflect.Map, reflect.Slice:
		if v.IsNil() {
			return nil, nil
		}
		key := nativeVisit{v.Kind(), v.Pointer()}
		if active[key] {
			return nil, &ValidationError{"ValueError", "cyclic native value"}
		}
		active[key] = true
		defer delete(active, key)
	}
	if record, ok := value.(nativeRecord); ok {
		return nativeJSONInput(record.nativeInput(), active)
	}
	switch v.Kind() {
	case reflect.Ptr:
		return nativeJSONInput(v.Elem().Interface(), active)
	case reflect.Slice, reflect.Array:
		out := make([]any, v.Len())
		for i := range out {
			item, err := nativeJSONInput(v.Index(i).Interface(), active)
			if err != nil {
				return nil, err
			}
			out[i] = item
		}
		return out, nil
	case reflect.Map:
		if v.Type().Key().Kind() != reflect.String {
			return nil, &ValidationError{"TypeError", "JSON object keys must be strings"}
		}
		out := map[string]any{}
		iter := v.MapRange()
		for iter.Next() {
			item, err := nativeJSONInput(iter.Value().Interface(), active)
			if err != nil {
				return nil, err
			}
			out[iter.Key().String()] = item
		}
		return out, nil
	}
	return value, nil
}

func marshalRecord(value any, normalize func(any) map[string]any) ([]byte, error) {
	normalized, err := normalizeNative(value, normalize)
	if err != nil {
		return nil, err
	}
	return json.Marshal(normalized)
}

func normalizeNative(value any, normalize func(any) map[string]any) (map[string]any, error) {
	// Keep opaque RawMessage references through Core; only typed containers adapt.
	input, err := nativeJSONInput(value, map[nativeVisit]bool{})
	if err != nil {
		return nil, err
	}
	if err = strictJSON(input); err != nil {
		return nil, err
	}
	return normalizeRecord(input, normalize)
}

// Boxing preserves native identity for overloaded APIs without deciding which
// records or values a particular API accepts. Those decisions belong to Core.
func boxNative(value any, active map[nativeVisit]bool) (any, error) {
	if value == nil {
		return map[string]any{"kind": "null"}, nil
	}
	if record, ok := value.(nativeRecord); ok {
		input, err := nativeJSONInput(value, active)
		if err != nil {
			return nil, err
		}
		if input == nil {
			return map[string]any{"kind": "invalid"}, nil
		}
		return map[string]any{"kind": "record", "value": input, "unions": record.nativeUnions()}, nil
	}
	if text, ok := value.(string); ok {
		return map[string]any{"kind": "string", "value": text}, nil
	}
	v := reflect.ValueOf(value)
	if v.Kind() != reflect.Slice && v.Kind() != reflect.Array {
		return map[string]any{"kind": "invalid"}, nil
	}
	if v.Kind() == reflect.Slice {
		key := nativeVisit{v.Kind(), v.Pointer()}
		if active[key] {
			return nil, &ValidationError{"ValueError", "cyclic native value"}
		}
		active[key] = true
		defer delete(active, key)
	}
	out := make([]any, v.Len())
	for i := range out {
		item, err := boxNative(v.Index(i).Interface(), active)
		if err != nil {
			return nil, err
		}
		out[i] = item
	}
	return map[string]any{"kind": "sequence", "value": out}, nil
}

func callNative[T any](value any, normalize func(any) map[string]any) (out T, err error) {
	canonical, err := normalizeNative(value, normalize)
	if err != nil {
		return out, err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return out, err
	}
	err = json.Unmarshal(wire, &out)
	if err == nil {
		retainCanonical(&out, canonical)
	}
	return out, err
}

// Adapt a typed Core result without serializing it through JSON. Inputs still
// obey the canonical boundary; the output may be a non-JSON native scalar.
func callNativeResult[T any](value any, call func(any) lmResult[T]) (out T, err error) {
	input, err := nativeJSONInput(value, map[nativeVisit]bool{})
	if err != nil {
		return out, err
	}
	if err = strictJSON(input); err != nil {
		return out, err
	}
	result := call(input)
	if result.Failure != nil {
		return out, &ValidationError{Type: result.Failure.Type, Message: result.Failure.Message}
	}
	return result.Value, nil
}

// Hydration retains already validated raw leaves from Core instead of the
// temporary JSON decoder's copies. Union wrappers delegate to their variant.
func retainCanonical(target any, source any) { retainCanonicalValue(reflect.ValueOf(target), source) }
func retainCanonicalValue(target reflect.Value, source any) {
	if !target.IsValid() {
		return
	}
	if target.Kind() == reflect.Ptr {
		if target.IsNil() {
			return
		}
		if restorer, ok := target.Interface().(interface{ retainCanonical(any) }); ok {
			restorer.retainCanonical(source)
			return
		}
		retainCanonicalValue(target.Elem(), source)
		return
	}
	if target.CanAddr() {
		if restorer, ok := target.Addr().Interface().(interface{ retainCanonical(any) }); ok {
			restorer.retainCanonical(source)
			return
		}
	}
	if target.Type() == reflect.TypeOf(json.RawMessage{}) {
		if raw, ok := source.(json.RawMessage); ok && target.CanSet() {
			target.Set(reflect.ValueOf(raw))
		}
		return
	}
	switch target.Kind() {
	case reflect.Struct:
		if !rt_is_object(source) {
			return
		}
		fields := rt_as_object(source)
		for i := 0; i < target.NumField(); i++ {
			key := strings.Split(target.Type().Field(i).Tag.Get("json"), ",")[0]
			if value, ok := fields[key]; ok && key != "" && key != "-" {
				retainCanonicalValue(target.Field(i), value)
			}
		}
	case reflect.Slice:
		if !rt_is_array(source) {
			return
		}
		values := rt_as_array(source)
		for i := 0; i < target.Len() && i < len(*values); i++ {
			retainCanonicalValue(target.Index(i), (*values)[i])
		}
	case reflect.Map:
		if target.Type().Key().Kind() != reflect.String || !rt_is_object(source) {
			return
		}
		fields := rt_as_object(source)
		iter := target.MapRange()
		for iter.Next() {
			if value, ok := fields[iter.Key().String()]; ok {
				item := reflect.New(target.Type().Elem()).Elem()
				item.Set(iter.Value())
				retainCanonicalValue(item, value)
				target.SetMapIndex(iter.Key(), item)
			}
		}
	}
}

func callBoxed[T any](value any, normalize func(any) map[string]any) (out T, err error) {
	boxed, err := boxNative(value, map[nativeVisit]bool{})
	if err != nil {
		return out, err
	}
	return callNative[T](boxed, normalize)
}

func projectNative[T any](value any, project func(any) map[string]any) (T, error) {
	out, err := callNative[struct {
		Value T `json:"value"`
	}](value, project)
	return out.Value, err
}

// Hydrate an omitted result using the caller-owned fallback. Core decides
// whether to include the field and validates the permitted fallback count.
func nativeResultOr[T any](result map[string]T, key string, fallback []T) T {
	if value, ok := result[key]; ok {
		return value
	}
	if len(fallback) > 0 {
		return fallback[0]
	}
	var zero T
	return zero
}
