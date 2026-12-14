package jsonschema

import (
	"encoding/binary"
	"hash/maphash"
	"math/big"
	"reflect"
	"slices"
	"strconv"
)

const (
	hashNull byte = iota
	hashFalse
	hashTrue
	hashNumber
	hashString
	hashArray
	hashObject
	hashUnsupported
)

type jsonVisit struct {
	typeOf   reflect.Type
	pointer  uintptr
	length   int
	capacity int
}

type jsonComparisonState struct {
	a []jsonVisit
	b []jsonVisit
}

func evaluateUniqueItems(schema *Schema, data []any) *EvaluationError {
	if schema.UniqueItems == nil || !*schema.UniqueItems {
		return nil
	}

	maxLength := len(data)

	if schema.Items != nil && schema.Items.Boolean != nil && !*schema.Items.Boolean {
		maxLength = min(len(schema.PrefixItems), len(data))
	}

	if maxLength <= 1 {
		return nil
	}

	var hashes map[uint64]int
	if maxLength <= maxPooledUniqueItems {
		pooled := uniqueItemsPool.Get().(*map[uint64]int)
		defer releaseUniqueItems(pooled)

		hashes = *pooled
	}

	if hashes == nil {
		hashes = make(map[uint64]int, maxLength)
	}

	seed := maphash.MakeSeed()
	number := Rat{new(big.Rat)}
	var collisions map[uint64][]int

	for i := range maxLength {
		item := data[i]
		var h maphash.Hash
		h.SetSeed(seed)
		hashJSONValue(&h, item, &number)
		hashValue := h.Sum64()

		first, exists := hashes[hashValue]
		if !exists {
			hashes[hashValue] = i
			continue
		}

		if deepEqualJSON(item, data[first]) {
			return uniqueItemsMismatch(first, i)
		}

		for _, previous := range collisions[hashValue] {
			if deepEqualJSON(item, data[previous]) {
				return uniqueItemsMismatch(previous, i)
			}
		}

		if collisions == nil {
			collisions = make(map[uint64][]int)
		}

		collisions[hashValue] = append(collisions[hashValue], i)
	}

	return nil
}

func uniqueItemsMismatch(first, second int) *EvaluationError {
	return NewEvaluationError("uniqueItems", "unique_items_mismatch",
		"Array items at indices {index1} and {index2} are not unique", map[string]any{
			"index1": first,
			"index2": second,
		})
}

func hashJSONValue(h *maphash.Hash, v any, number *Rat) {
	var inline [8]jsonVisit
	hashJSONValueState(h, v, inline[:0], number)
}

func hashJSONValueState(h *maphash.Hash, v any, active []jsonVisit, scratch *Rat) {
	if number, ok := numberRatInto(scratch, v); ok {
		if number == nil {
			_ = h.WriteByte(hashUnsupported)
			return
		}

		writeHashNumber(h, number)
		return
	}

	switch val := v.(type) {
	case nil:
		_ = h.WriteByte(hashNull)

	case bool:
		if val {
			_ = h.WriteByte(hashTrue)
		} else {
			_ = h.WriteByte(hashFalse)
		}

	case string:
		writeHashString(h, hashString, val)

	case []any:
		var ok bool
		active, ok = enterJSONValue(active, reflect.ValueOf(val))
		if !ok {
			_ = h.WriteByte(hashUnsupported)
			return
		}

		writeHashLength(h, hashArray, len(val))
		for _, item := range val {
			hashJSONValueState(h, item, active, scratch)
		}

	case map[string]any:
		var ok bool
		active, ok = enterJSONValue(active, reflect.ValueOf(val))
		if !ok {
			_ = h.WriteByte(hashUnsupported)
			return
		}

		var inline [16]string
		keys := inline[:0]
		if len(val) > len(inline) {
			keys = make([]string, 0, len(val))
		}

		for key := range val {
			keys = append(keys, key)
		}

		slices.Sort(keys)
		writeHashLength(h, hashObject, len(keys))
		for _, key := range keys {
			writeHashString(h, hashString, key)
			hashJSONValueState(h, val[key], active, scratch)
		}

	default:
		hashJSONValueReflect(h, reflect.ValueOf(v), active, scratch)
	}
}

func writeHashNumber(h *maphash.Hash, number *Rat) {
	var inline [64]byte
	numerator := number.Num()
	integral := number.IsInt()
	var value []byte
	switch {
	case integral && numerator.IsInt64():
		value = strconv.AppendInt(inline[:0], numerator.Int64(), 10)
	case integral && numerator.IsUint64():
		value = strconv.AppendUint(inline[:0], numerator.Uint64(), 10)
	default:
		value = numerator.Append(inline[:0], 10)
		if !integral {
			value = append(value, '/')
			value = number.Denom().Append(value, 10)
		}
	}

	writeHashLength(h, hashNumber, len(value))
	_, _ = h.Write(value)
}

func writeHashLength(h *maphash.Hash, tag byte, length int) {
	_ = h.WriteByte(tag)
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], uint64(length)) //nolint:gosec // Length framing only.
	_, _ = h.Write(buf[:])
}

func writeHashString(h *maphash.Hash, tag byte, value string) {
	writeHashLength(h, tag, len(value))
	_, _ = h.WriteString(value)
}

func hashJSONValueReflect(h *maphash.Hash, rv reflect.Value, active []jsonVisit, scratch *Rat) {
	var ok bool
	rv, ok = indirectJSONValue(rv)
	if !ok {
		_ = h.WriteByte(hashUnsupported)
		return
	}

	if !rv.IsValid() {
		_ = h.WriteByte(hashNull)
		return
	}

	if rv.CanInterface() {
		if number, ok := numberRatInto(scratch, rv.Interface()); ok {
			if number == nil {
				_ = h.WriteByte(hashUnsupported)
				return
			}

			writeHashNumber(h, number)
			return
		}
	}

	switch rv.Kind() {
	case reflect.Bool:
		if rv.Bool() {
			_ = h.WriteByte(hashTrue)
		} else {
			_ = h.WriteByte(hashFalse)
		}

	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return

	case reflect.String:
		writeHashString(h, hashString, rv.String())

	case reflect.Slice, reflect.Array:
		var ok bool
		active, ok = enterJSONValue(active, rv)
		if !ok {
			_ = h.WriteByte(hashUnsupported)
			return
		}

		writeHashLength(h, hashArray, rv.Len())
		for i := range rv.Len() {
			hashJSONValueReflect(h, rv.Index(i), active, scratch)
		}

	case reflect.Map:
		if rv.Type().Key().Kind() != reflect.String {
			_ = h.WriteByte(hashUnsupported)
			return
		}

		active, ok = enterJSONValue(active, rv)
		if !ok {
			_ = h.WriteByte(hashUnsupported)
			return
		}

		var inline [16]string
		keys := inline[:0]
		if rv.Len() > len(inline) {
			keys = make([]string, 0, rv.Len())
		}

		for _, key := range rv.MapKeys() {
			keys = append(keys, key.String())
		}

		slices.Sort(keys)
		writeHashLength(h, hashObject, len(keys))
		for _, key := range keys {
			writeHashString(h, hashString, key)
			hashJSONValueReflect(h, mapValueByString(rv, key), active, scratch)
		}

	case reflect.Invalid, reflect.Interface, reflect.Pointer, reflect.Uintptr, reflect.Complex64, reflect.Complex128,
		reflect.Chan, reflect.Func, reflect.Struct, reflect.UnsafePointer:
		_ = h.WriteByte(hashUnsupported)
	}
}

// deepEqualJSON performs deep equality comparison for JSON values.

func deepEqualJSON(a, b any) bool {
	var aInline, bInline [8]jsonVisit
	state := jsonComparisonState{a: aInline[:0], b: bInline[:0]}
	return deepEqualJSONReflect(reflect.ValueOf(a), reflect.ValueOf(b), state)
}

// deepEqualJSONReflect performs reflection-based deep equality.
func deepEqualJSONReflect(a, b reflect.Value, state jsonComparisonState) bool {
	var aOK, bOK bool
	a, aOK = indirectJSONValue(a)
	b, bOK = indirectJSONValue(b)
	if !aOK || !bOK {
		return false
	}
	if !a.IsValid() || !b.IsValid() {
		return !a.IsValid() && !b.IsValid()
	}

	if a.CanInterface() && b.CanInterface() {
		ra, aIsNumber := numberRat(a.Interface())
		rb, bIsNumber := numberRat(b.Interface())
		if aIsNumber || bIsNumber {
			return aIsNumber && bIsNumber && ra != nil && rb != nil && ra.Cmp(rb.Rat) == 0
		}
	}

	switch {
	case a.Kind() == reflect.Bool && b.Kind() == reflect.Bool:
		return a.Bool() == b.Bool()

	case a.Kind() == reflect.String && b.Kind() == reflect.String:
		return a.String() == b.String()

	case isArrayKind(a.Kind()) && isArrayKind(b.Kind()):
		if a.Len() != b.Len() {
			return false
		}
		if !state.enter(a, b) {
			return false
		}
		for i := range a.Len() {
			if !deepEqualJSONReflect(a.Index(i), b.Index(i), state) {
				return false
			}
		}
		return true

	case a.Kind() == reflect.Map && b.Kind() == reflect.Map:
		if a.Type().Key().Kind() != reflect.String || b.Type().Key().Kind() != reflect.String || a.Len() != b.Len() {
			return false
		}
		if !state.enter(a, b) {
			return false
		}
		for _, key := range a.MapKeys() {
			bValue := mapValueByString(b, key.String())
			if !bValue.IsValid() || !deepEqualJSONReflect(a.MapIndex(key), bValue, state) {
				return false
			}
		}
		return true
	}

	return false
}

func indirectJSONValue(value reflect.Value) (reflect.Value, bool) {
	var inline [8]jsonVisit
	pointers := inline[:0]
	for value.IsValid() && (value.Kind() == reflect.Interface || value.Kind() == reflect.Pointer) {
		if value.IsNil() {
			return reflect.Value{}, true
		}
		if value.Kind() == reflect.Pointer {
			var ok bool
			pointers, ok = enterJSONValue(pointers, value)
			if !ok {
				return reflect.Value{}, false
			}
		}
		value = value.Elem()
	}
	return value, true
}

func (state *jsonComparisonState) enter(a, b reflect.Value) bool {
	var aOK bool
	state.a, aOK = enterJSONValue(state.a, a)
	if !aOK {
		return false
	}
	var bOK bool
	state.b, bOK = enterJSONValue(state.b, b)
	return bOK
}

func referenceJSONVisit(value reflect.Value) (jsonVisit, bool) {
	if value.Kind() != reflect.Map && value.Kind() != reflect.Pointer && value.Kind() != reflect.Slice {
		return jsonVisit{}, false
	}
	return makeJSONVisit(value), true
}

func makeJSONVisit(value reflect.Value) jsonVisit {
	visit := jsonVisit{typeOf: value.Type(), pointer: value.Pointer()}
	if value.Kind() == reflect.Slice {
		visit.length = value.Len()
		visit.capacity = value.Cap()
	}
	return visit
}

func enterJSONValue(active []jsonVisit, value reflect.Value) ([]jsonVisit, bool) {
	visit, tracked := referenceJSONVisit(value)
	if !tracked {
		return active, true
	}
	if slices.Contains(active, visit) {
		return active, false
	}
	return append(active, visit), true
}

func isArrayKind(kind reflect.Kind) bool {
	return kind == reflect.Array || kind == reflect.Slice
}

func mapValueByString(value reflect.Value, key string) reflect.Value {
	mapKey := reflect.New(value.Type().Key()).Elem()
	mapKey.SetString(key)
	return value.MapIndex(mapKey)
}
