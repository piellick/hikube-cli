package ojson

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestDecodeKeepsKeyOrder(t *testing.T) {
	v, err := Decode([]byte(` {"zeta": 1, "alpha": {"b": [1, 2.5, "x", true, null], "a": {}}, "mid": "é\n\"q\" é 😀"} `))
	if err != nil {
		t.Fatal(err)
	}
	m := v.(*Map)
	if got := m.Keys(); !reflect.DeepEqual(got, []string{"zeta", "alpha", "mid"}) {
		t.Errorf("keys = %v", got)
	}
	inner, _ := m.Get("alpha")
	if got := inner.(*Map).Keys(); !reflect.DeepEqual(got, []string{"b", "a"}) {
		t.Errorf("inner keys = %v", got)
	}
	if s, _ := m.Get("mid"); s != "é\n\"q\" é 😀" {
		t.Errorf("string = %q", s)
	}
	if n, _ := m.Get("zeta"); n != json.Number("1") {
		t.Errorf("number = %#v", n)
	}

	compact, err := Marshal(v, "")
	if err != nil {
		t.Fatal(err)
	}
	want := `{"zeta":1,"alpha":{"b":[1,2.5,"x",true,null],"a":{}},"mid":"é\n\"q\" é 😀"}`
	if string(compact) != want {
		t.Errorf("compact = %s", compact)
	}
	pretty, _ := Marshal(v, "  ")
	if !strings.HasPrefix(string(pretty), "{\n  \"zeta\": 1,\n  \"alpha\": {\n    \"b\": [\n      1,") {
		t.Errorf("pretty = %s", pretty)
	}
}

func TestDecodeScalarsAndErrors(t *testing.T) {
	for in, want := range map[string]any{
		`"x"`: "x", `12`: json.Number("12"), `-1.5e3`: json.Number("-1.5e3"), `true`: true, `false`: false, `null`: nil,
	} {
		got, err := Decode([]byte(in))
		if err != nil || got != want {
			t.Errorf("Decode(%s) = %#v, %v", in, got, err)
		}
	}
	if v, err := Decode([]byte(`[]`)); err != nil || len(v.([]any)) != 0 {
		t.Errorf("empty array: %#v, %v", v, err)
	}
	for _, in := range []string{``, `{`, `{"a":}`, `[1,]`, `{"a":1} x`, `nul`, `{'a':1}`} {
		if _, err := Decode([]byte(in)); err == nil {
			t.Errorf("Decode(%q) succeeded", in)
		}
	}
}

func TestMapOperations(t *testing.T) {
	m := NewMap()
	m.Set("b", 1)
	m.Set("a", 2)
	m.Set("b", 3) // keeps its position
	if got := m.Keys(); !reflect.DeepEqual(got, []string{"b", "a"}) {
		t.Errorf("keys = %v", got)
	}
	if got := m.SortedKeys(); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Errorf("sorted = %v", got)
	}
	m.Delete("b")
	if m.Has("b") || m.Len() != 1 {
		t.Errorf("delete failed: %v", m.Keys())
	}
	var nilMap *Map
	if nilMap.Len() != 0 || nilMap.Has("x") {
		t.Error("a nil map must behave as empty")
	}
}

func TestPlainConversion(t *testing.T) {
	v, _ := Decode([]byte(`{"n": 20, "f": 1.5, "big": 9007199254740993, "l": [{"k": "v"}]}`))
	plain := ToPlain(v).(map[string]any)
	if plain["n"] != float64(20) || plain["f"] != 1.5 {
		t.Errorf("numbers = %#v %#v", plain["n"], plain["f"])
	}
	if plain["big"] != "9007199254740993" {
		t.Errorf("an integer beyond 2^53 must not be rounded, got %#v", plain["big"])
	}
	back := FromPlain(plain).(*Map)
	if got := back.Keys(); !reflect.DeepEqual(got, []string{"big", "f", "l", "n"}) {
		t.Errorf("keys = %v", got)
	}
	out, _ := Marshal(back, "")
	if string(out) != `{"big":"9007199254740993","f":1.5,"l":[{"k":"v"}],"n":20}` {
		t.Errorf("marshal = %s", out)
	}
}
