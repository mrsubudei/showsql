package showsql

import (
	"bytes"
	"os"
	"text/template"

	"github.com/pkg/errors"
)

const templateMainFile = `
package main

import (
	{{- range .Imports }}
    	{{.}}
	{{- end }}
)

func main(){
	{{- if .HasReceiver }}
	impl := showsqlReceiver()
	{{- else }}
	impl := {{.StructName}}{}
	{{- end }}

	{{- range $i, $argType := .Arguments }}
		{{- $expr := index $.ArgExprs $i }}
		{{- if ne $expr "" }}
			arg{{$i}} := {{$expr}}
		{{- else if eq $argType "context.Context" }}
			arg{{$i}} := context.Background()
		{{- else }}
    		var tmp{{$i}} {{$argType}}
			populated{{$i}} := ShowsqlPopulate(tmp{{$i}})
			arg{{$i}}, _ := populated{{$i}}.({{$argType}})
		{{- end }}
	{{- end }}

	{{ if .ReturnsError }}{{ range .Blanks }}_, {{ end }}err := {{ end -}}
	impl.{{.CallMethodName}}(
	{{- range $i, $argType := .Arguments }}
    	arg{{$i}},
	{{- end }}
	)
	{{- if .ReturnsError }}
	if err != nil && showsqlPrinted == 0 {
		fmt.Fprintln(os.Stderr, "showsql: no query was printed, the method returned an error:", err)
	}
	{{- end }}
}
`

type GenerateData struct {
	StructName     string
	CallMethodName string
	Arguments      []string
	ArgExprs       []string
	HasReceiver    bool
	Imports        []string
	// ReturnsError means the last result of the method is an error; Blanks
	// is the number of the other results
	ReturnsError bool
	Blanks       []struct{}
}

func GenerateMainFile(data GenerateData, destDir string) error {
	tmpl, err := template.New("generated").Parse(templateMainFile)
	if err != nil {
		return errors.Wrap(err, "template.New.Parse")
	}

	return executeTemplate(tmpl, data, destDir)
}

// executeTemplate writes the result of tmpl to the file path.
func executeTemplate(tmpl *template.Template, data any, path string) error {
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return errors.Wrap(err, "tmpl.Execute")
	}

	return errors.Wrap(os.WriteFile(path, buf.Bytes(), 0o644), "os.WriteFile")
}

func GeneratePrintingFile(destDir string) error {
	err := os.WriteFile(destDir, []byte(templatePrintingFile), 0o644)

	return errors.Wrap(err, "os.WriteFile")
}

// templatePrintingFile prints queries as marker lines with JSON; showsql
// reads them from the output of the program and formats them (formatting
// libraries cannot be imported here, since this code is compiled in the
// user's module).
const templatePrintingFile = `
package main

import (
	"encoding/json"
	"fmt"
)

// showsqlPrinted is the number of printed queries
var showsqlPrinted int

func ShowsqlPrint(sql string, args interface{}, err error) {
	showsqlPrinted++

	if args == nil {
		args = []interface{}{} // print "[]" for a query without arguments
	}

	record := map[string]string{"sql": sql, "args": fmt.Sprint(args)}
	if err != nil {
		record["err"] = err.Error()
	}

	data, _ := json.Marshal(record)
	fmt.Println("` + queryMarker + `" + string(data))
}

func ShowsqlPrintSqlizer(s interface {
	ToSql() (string, []interface{}, error)
}) {
	sql, args, err := s.ToSql()
	ShowsqlPrint(sql, args, err)
}
`

func GeneratePopulatingFile(flags Flags, destDir string) error {
	tmpl, err := template.New("generated").Parse(templatePopulatingFile)
	if err != nil {
		return errors.Wrap(err, "template.New.Parse")
	}

	return executeTemplate(tmpl, flags, destDir)
}

const templatePopulatingFile = `
package main

import (
	"math"
	"reflect"
	"strconv"
	"time"
)

const (
	allIntsZero     = {{.AllIntsZero}}
	allStringsEmpty = {{.AllStrsEmpty}}
	allBoolsFalse   = {{.AllboolsFalse}}
	allTimeEmpty    = {{.AllTimeEmpty}}
)

const elemsCount = {{.ElemsCount}}

func isPrime(n int) bool {
	if n <= 1 {
		return false
	}

	for i := 2; i*i <= n; i++ {
		if n%i == 0 {
			return false
		}
	}

	return true
}

func GetNextInt() func() int {
	val := 5

	return func() int {
		if allIntsZero {
			return 0
		}

		val++

		for i := val; i < math.MaxInt32; i++ {
			if isPrime(i) {
				val = i

				break
			}
		}

		return val
	}
}

func GetNextString() func() string {
	val := "str"
	suffix := 0

	return func() string {
		if allStringsEmpty {
			return ""
		}

		suffix++

		return val + strconv.Itoa(suffix)
	}
}

func GetNextTime() func() time.Time {
	val := time.Date(2025, 1, 0, 15, 0, 0, 0, time.UTC)

	return func() time.Time {
		if allTimeEmpty {
			return time.Time{}
		}

		val = val.Add(time.Hour * 24)

		return val
	}
}

var (
	NextInt  = GetNextInt()
	NextStr  = GetNextString()
	NextTime = GetNextTime()
)

var nesting int

const maxNesting = 10000

func ShowsqlPopulate(input interface{}) interface{} {
	if input == nil {
		return nil
	}

	t := reflect.TypeOf(input)

	isPointer := false
	if t.Kind() == reflect.Pointer {
		isPointer = true
		t = t.Elem()
	}

	elem := reflect.New(t).Elem()

	switch t.Kind() {
	case
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64, reflect.String, reflect.Bool, reflect.Chan, reflect.Func:

		populated := populatePrimitive(t)

		return getValuePointerType(t, populated, isPointer)
	case reflect.Struct:
		populated := populateCommonStruct(t)

		return getValuePointerType(t, populated, isPointer)
	case reflect.Slice:
		populated := populateSlice(elem)

		return getValuePointerType(t, populated, isPointer)
	case reflect.Array:
		populated := populateArray(elem)

		return getValuePointerType(t, populated, isPointer)
	case reflect.Map:
		populated := populateMap(elem)

		return getValuePointerType(t, populated, isPointer)
	}

	return nil
}

func populateSlice(input reflect.Value) reflect.Value {
	if nesting >= maxNesting {
		return input
	}
	nesting++

	elemType := input.Type().Elem()

	// interface elements cannot be populated, so return an empty slice
	// instead of a slice of nils ([]interface{}{nil} in printed args)
	if elemType.Kind() == reflect.Interface {
		return reflect.MakeSlice(input.Type(), 0, 0)
	}

	slice := reflect.MakeSlice(input.Type(), elemsCount, elemsCount)
	isPointer := false

	if elemType.Kind() == reflect.Ptr {
		isPointer = true
		elemType = elemType.Elem()
	}

	for i := 0; i < elemsCount; i++ {
		elem := reflect.New(elemType).Elem()
		var populated reflect.Value

		switch elem.Kind() {
		case
			reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
			reflect.Float32, reflect.Float64, reflect.String, reflect.Bool, reflect.Chan, reflect.Func:

			populated = populatePrimitive(elem.Type())
		case reflect.Struct:
			populated = populateCommonStruct(elem.Type())
		case reflect.Slice:
			populated = populateSlice(elem)
		case reflect.Array:
			populated = populateArray(elem)
		case reflect.Map:
			populated = populateMap(elem)
		default:
			populated = reflect.Zero(elem.Type())
		}

		elem.Set(populated.Convert(elem.Type()))

		if isPointer {
			ptr := reflect.New(elemType)
			ptr.Elem().Set(elem)
			elem = ptr
		}

		slice.Index(i).Set(elem)
	}

	return slice
}

func populateArray(input reflect.Value) reflect.Value {
	if nesting >= maxNesting {
		return input
	}
	nesting++

	elemType := input.Type().Elem()
	arrayType := reflect.ArrayOf(input.Len(), elemType)
	array := reflect.New(arrayType).Elem()
	isPointer := false

	if elemType.Kind() == reflect.Ptr {
		isPointer = true
		elemType = elemType.Elem()
	}

	for i := 0; i < input.Len(); i++ {
		elem := reflect.New(elemType).Elem()

		switch elem.Kind() {
		case
			reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
			reflect.Float32, reflect.Float64, reflect.String, reflect.Bool, reflect.Chan, reflect.Func:

			elem.Set(populatePrimitive(elemType).Convert(elemType))
		case reflect.Struct:
			elem.Set(populateCommonStruct(elemType))
		case reflect.Slice:
			elem.Set(populateSlice(elem).Convert(elemType))
		case reflect.Array:
			elem.Set(populateArray(elem).Convert(elemType))
		case reflect.Map:
			elem.Set(populateMap(elem).Convert(elemType))
		default:
			elem.Set(reflect.Zero(elem.Type()))
		}

		if isPointer {
			ptr := reflect.New(elemType)
			ptr.Elem().Set(elem)
			elem = ptr
		}

		array.Index(i).Set(elem)
	}

	return array
}

func populateMap(input reflect.Value) reflect.Value {
	if nesting >= maxNesting {
		return input
	}
	nesting++

	keyType := input.Type().Key()
	valType := input.Type().Elem()
	mapInstance := reflect.MakeMap(input.Type())

	isKeyPointer := false
	isValPointer := false

	if keyType.Kind() == reflect.Ptr {
		isKeyPointer = true
		keyType = keyType.Elem()
	}

	if valType.Kind() == reflect.Ptr {
		isValPointer = true
		valType = valType.Elem()
	}

	for i := 0; i < elemsCount; i++ {
		key := reflect.New(keyType).Elem()
		var populatedKey reflect.Value

		switch key.Kind() {
		case
			reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
			reflect.Float32, reflect.Float64, reflect.String, reflect.Bool, reflect.Chan, reflect.Func:

			populatedKey = populatePrimitive(key.Type())
		case reflect.Struct:
			populatedKey = populateCommonStruct(key.Type())
		case reflect.Array:
			populatedKey = populateArray(key)
		default:
			populatedKey = reflect.Zero(key.Type())
		}

		tmpKey := populatedKey
		populatedKey = getValuePointer(key.Type(), tmpKey, isKeyPointer)

		val := reflect.New(valType).Elem()
		var populatedVal reflect.Value

		switch val.Kind() {
		case
			reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
			reflect.Float32, reflect.Float64, reflect.String, reflect.Bool, reflect.Chan, reflect.Func:

			populatedVal = populatePrimitive(val.Type())
		case reflect.Struct:
			populatedVal = populateCommonStruct(val.Type())
		case reflect.Slice:
			populatedVal = populateSlice(val)
		case reflect.Array:
			populatedVal = populateArray(val)
		case reflect.Map:
			populatedVal = populateMap(val)
		}

		tmpVal := populatedVal
		populatedVal = getValuePointer(val.Type(), tmpVal, isValPointer)

		mapInstance.SetMapIndex(populatedKey, populatedVal)
	}

	return mapInstance
}

func populateStruct(t reflect.Type) reflect.Value {
	newInstance := reflect.New(t).Elem()

	if nesting >= maxNesting {
		return newInstance
	}
	nesting++

	for i := 0; i < t.NumField(); i++ {
		fieldValue := newInstance.Field(i)
		if !fieldValue.CanSet() {
			continue
		}

		fieldType := fieldValue.Type()
		isPointer := false
		if fieldType.Kind() == reflect.Pointer {
			isPointer = true
			fieldType = fieldType.Elem()
		}

		field := reflect.New(fieldType).Elem()
		var populated reflect.Value

		switch field.Kind() {
		case
			reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
			reflect.Float32, reflect.Float64, reflect.String, reflect.Bool, reflect.Chan, reflect.Func:

			populated = populatePrimitive(field.Type())
		case reflect.Struct:
			populated = populateCommonStruct(field.Type())
		case reflect.Slice:
			populated = populateSlice(field)
		case reflect.Array:
			populated = populateArray(field)
		case reflect.Map:
			populated = populateMap(field)
		default:
			populated = reflect.Zero(field.Type())
		}

		tmp := populated
		populated = getValuePointer(field.Type(), tmp, isPointer)
		fieldValue.Set(populated)
	}

	return newInstance
}

func populatePrimitive(t reflect.Type) reflect.Value {
	var value interface{}
	switch t.Kind() {
	case reflect.Int:
		value = NextInt()
	case reflect.Int8:
		value = int8(NextInt())
	case reflect.Int16:
		value = int16(NextInt())
	case reflect.Int32:
		value = int32(NextInt())
	case reflect.Int64:
		value = int64(NextInt())
	case reflect.Uint:
		value = uint(NextInt())
	case reflect.Uint8:
		value = uint8(NextInt())
	case reflect.Uint16:
		value = uint16(NextInt())
	case reflect.Uint32:
		value = uint32(NextInt())
	case reflect.Uint64:
		value = uint64(NextInt())
	case reflect.Float32:
		value = float32(NextInt())
	case reflect.Float64:
		value = float64(NextInt())
	case reflect.String:
		value = NextStr()
	case reflect.Bool:
		if allBoolsFalse {
			value = false
		} else {
			value = true
		}
	case reflect.Chan:
		value = reflect.MakeChan(t, 0).Interface()
	case reflect.Func:
		fn := reflect.MakeFunc(t, func(args []reflect.Value) (results []reflect.Value) {
			for i := 0; i < t.NumOut(); i++ {
				outType := t.Out(i)

				isPointer := false
				if outType.Kind() == reflect.Pointer {
					isPointer = true
					outType = outType.Elem()
				}

				outValue := reflect.New(outType).Elem()
				var populated reflect.Value

				switch outValue.Kind() {
				case
					reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
					reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
					reflect.Float32, reflect.Float64, reflect.String, reflect.Bool, reflect.Chan, reflect.Func:

					populated = populatePrimitive(outValue.Type())
				case reflect.Struct:
					populated = populateCommonStruct(outValue.Type())
				case reflect.Slice:
					populated = populateSlice(outValue)
				case reflect.Array:
					populated = populateArray(outValue)
				case reflect.Map:
					populated = populateMap(outValue)
				default:
					results = append(results, reflect.Zero(t.Out(i)))

					continue
				}

				tmp := populated
				populated = getValuePointer(outType, tmp, isPointer)
				results = append(results, populated)
			}

			return
		})

		value = fn.Interface()
	}

	return reflect.ValueOf(value)
}

func populateCommonStruct(t reflect.Type) reflect.Value {
	if t == reflect.TypeOf(time.Time{}) {
		return reflect.ValueOf(NextTime())
	}

	return populateStruct(t)
}

func getValuePointerType(t reflect.Type, populated reflect.Value, isPointer bool) interface{} {
	if isPointer {
		ptr := reflect.New(t)
		ptr.Elem().Set(populated.Convert(t))

		return ptr.Interface()
	}

	return populated.Convert(t).Interface()
}

func getValuePointer(t reflect.Type, populated reflect.Value, isPointer bool) reflect.Value {
	if isPointer {
		ptr := reflect.New(t)
		ptr.Elem().Set(populated.Convert(t))

		return ptr
	}

	return populated.Convert(t)
}
`
