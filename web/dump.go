package web

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
	"time"
)

// ---------- Data dump: everything a template can reach ----------

// maxDumpDepth limits how deep dumpTemplateData descends. Template data is a tree of
// a few levels (PageData → Data → list → element → field); the limit only stops
// method results that build new values without end.
const maxDumpDepth = 16

// dumpIndent is the indentation per level of the dump.
const dumpIndent = "  "

// Types that the dump writes as one value instead of descending into them: their
// fields are unexported anyway, and their methods (time.Time.UTC …) only return
// more of the same.
var (
	timeType     = reflect.TypeFor[time.Time]()
	durationType = reflect.TypeFor[time.Duration]()
	locationType = reflect.TypeFor[time.Location]()
	errorType    = reflect.TypeFor[error]()
)

// dumpTemplateData writes everything a template can reach from value as indented text:
// exported fields (also promoted ones), map entries, slice elements and the results of
// exported methods without arguments – called the way a template calls them (one result,
// or a result and an error). It is the tool to see what a page hands to its templates:
// theme authors use it in the development system ({{dump .}}), and the integration tests
// render every page with it to prove that no data reaches a template that the viewer may
// not see. Unexported fields and methods with arguments (.User.Can) stay out, because a
// template cannot reach them either.
func dumpTemplateData(value any) string {
	dumper := dataDumper{visited: map[visitedPointer]bool{}}
	dumper.writeValue(reflect.ValueOf(value), 0)
	return dumper.text.String()
}

// dataDumper collects the text of one dump.
type dataDumper struct {
	text strings.Builder
	// visited remembers pointers already written, so that cycles end and shared
	// values appear only once.
	visited map[visitedPointer]bool
}

// visitedPointer identifies a written pointer; the type belongs to it, because a
// struct and its first field share the address.
type visitedPointer struct {
	address uintptr
	pointer reflect.Type
}

// writeLine writes one line at the indentation of depth.
func (dumper *dataDumper) writeLine(depth int, text string) {
	dumper.text.WriteString(strings.Repeat(dumpIndent, depth))
	dumper.text.WriteString(text)
	dumper.text.WriteByte('\n')
}

// writeValue writes value at the indentation of depth: interfaces and pointers are
// followed (pointers once), everything else goes to writeContents together with the
// receiver whose methods a template could call on it.
func (dumper *dataDumper) writeValue(value reflect.Value, depth int) {
	if !value.IsValid() {
		dumper.writeLine(depth, "nil")
		return
	}
	if depth > maxDumpDepth {
		dumper.writeLine(depth, "…")
		return
	}
	switch value.Kind() {
	case reflect.Interface:
		if value.IsNil() {
			dumper.writeLine(depth, "nil")
			return
		}
		dumper.writeValue(value.Elem(), depth)
		return
	case reflect.Pointer:
		if value.IsNil() {
			dumper.writeLine(depth, "nil")
			return
		}
		key := visitedPointer{address: value.Pointer(), pointer: value.Type()}
		if dumper.visited[key] {
			dumper.writeLine(depth, "(see above) "+value.Type().String())
			return
		}
		dumper.visited[key] = true
		// The methods of the pointer type include those of the element type
		dumper.writeContents(value.Elem(), value, depth)
		return
	}
	// A template calls pointer methods on addressable values as well (fields of a
	// struct reached through a pointer, slice elements)
	methodReceiver := value
	if value.CanAddr() {
		methodReceiver = value.Addr()
	}
	dumper.writeContents(value, methodReceiver, depth)
}

// writeContents writes the content of value (fields, entries, elements or the
// value itself) and then the results of the methods of methodReceiver.
func (dumper *dataDumper) writeContents(value, methodReceiver reflect.Value, depth int) {
	// 1. Types written as one value
	switch value.Type() {
	case timeType, durationType:
		dumper.writeLine(depth, fmt.Sprint(valueInterface(value)))
		return
	case locationType:
		if location, isLocation := valueInterface(methodReceiver).(*time.Location); isLocation {
			dumper.writeLine(depth, "time.Location "+location.String())
		} else {
			dumper.writeLine(depth, "time.Location")
		}
		return
	}

	// 2. Content by kind
	switch value.Kind() {
	case reflect.Struct:
		dumper.writeLine(depth, value.Type().String())
		dumper.writeStructFields(value, depth+1)
	case reflect.Map:
		dumper.writeLine(depth, fmt.Sprintf("%s (%d)", value.Type(), value.Len()))
		dumper.writeMapEntries(value, depth+1)
	case reflect.Slice, reflect.Array:
		if value.Kind() == reflect.Slice && value.Type().Elem().Kind() == reflect.Uint8 {
			dumper.writeLine(depth, fmt.Sprintf("%q", value.Bytes()))
			break
		}
		if isSimpleKind(value.Type().Elem().Kind()) {
			// Lists of simple values (IDs, a UUID as [16]byte) on one line
			elements := make([]string, value.Len())
			for i := range value.Len() {
				elements[i] = fmt.Sprintf("%#v", valueInterface(value.Index(i)))
			}
			dumper.writeLine(depth, fmt.Sprintf("%s [%s]", value.Type(), strings.Join(elements, " ")))
			break
		}
		dumper.writeLine(depth, fmt.Sprintf("%s (%d)", value.Type(), value.Len()))
		for i := range value.Len() {
			dumper.writeLine(depth+1, fmt.Sprintf("[%d]", i))
			dumper.writeValue(value.Index(i), depth+2)
		}
	case reflect.String:
		dumper.writeLine(depth, fmt.Sprintf("%q", value.String()))
	case reflect.Func, reflect.Chan, reflect.UnsafePointer:
		dumper.writeLine(depth, "("+value.Kind().String()+")")
	default:
		dumper.writeLine(depth, fmt.Sprint(valueInterface(value)))
	}

	// 3. Methods (after the content, so that the fields come first)
	dumper.writeMethodResults(methodReceiver, depth+1)
}

// writeStructFields writes the fields a template can reach: exported ones and the
// embedded ones (also unexported embedded structs, because their exported fields are
// promoted and reachable from the template).
func (dumper *dataDumper) writeStructFields(value reflect.Value, depth int) {
	structType := value.Type()
	for i := range structType.NumField() {
		field := structType.Field(i)
		if !field.IsExported() && !field.Anonymous {
			continue
		}
		dumper.writeLine(depth, field.Name+":")
		dumper.writeValue(value.Field(i), depth+1)
	}
}

// writeMapEntries writes the entries of a map sorted by key, so that the dump of
// the same data always looks the same.
func (dumper *dataDumper) writeMapEntries(value reflect.Value, depth int) {
	keys := value.MapKeys()
	sort.Slice(keys, func(first, second int) bool {
		return fmt.Sprint(valueInterface(keys[first])) < fmt.Sprint(valueInterface(keys[second]))
	})
	for _, key := range keys {
		dumper.writeLine(depth, fmt.Sprintf("[%v]", valueInterface(key)))
		dumper.writeValue(value.MapIndex(key), depth+1)
	}
}

// writeMethodResults calls every exported method of receiver that a template could
// call without arguments and writes its result. A method that panics (e.g. on a nil
// field) is written as such; the template would fail there too.
func (dumper *dataDumper) writeMethodResults(receiver reflect.Value, depth int) {
	if !receiver.IsValid() || receiver.Kind() == reflect.Interface {
		return
	}
	receiverType := receiver.Type()
	for i := range receiverType.NumMethod() {
		method := receiverType.Method(i)
		if !method.IsExported() {
			continue
		}
		methodType := receiver.Method(i).Type()
		if methodType.NumIn() != 0 || !isTemplateCallable(methodType) {
			continue
		}
		result, isPanic := callMethod(receiver.Method(i))
		if isPanic {
			dumper.writeLine(depth, method.Name+"(): (panic)")
			continue
		}
		dumper.writeLine(depth, method.Name+"():")
		dumper.writeValue(result, depth+1)
	}
}

// isTemplateCallable reports whether a template can call a method of this type: one
// result, or two with an error as the second (text/template's rule).
func isTemplateCallable(methodType reflect.Type) bool {
	switch methodType.NumOut() {
	case 1:
		return true
	case 2:
		return methodType.Out(1) == errorType
	}
	return false
}

// callMethod calls a method without arguments and returns its first result;
// isPanic reports a panic in the method.
func callMethod(method reflect.Value) (result reflect.Value, isPanic bool) {
	defer func() {
		if recover() != nil {
			result, isPanic = reflect.Value{}, true
		}
	}()
	return method.Call(nil)[0], false
}

// isSimpleKind reports whether values of this kind are written as one value (no
// fields, entries or elements of their own).
func isSimpleKind(kind reflect.Kind) bool {
	switch kind {
	case reflect.Bool, reflect.String,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64:
		return true
	}
	return false
}

// valueInterface returns the value of a simple field for fmt – also for fields that
// reflect does not hand out with Interface() (reached through unexported embedding).
func valueInterface(value reflect.Value) any {
	if value.CanInterface() {
		return value.Interface()
	}
	switch value.Kind() {
	case reflect.Bool:
		return value.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return value.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return value.Uint()
	case reflect.Float32, reflect.Float64:
		return value.Float()
	case reflect.String:
		return value.String()
	}
	return "(" + value.Type().String() + ")"
}
