package xmlrpc

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func resp(value string) []byte {
	return []byte(`<?xml version="1.0"?><methodResponse><params><param><value>` + value + `</value></param></params></methodResponse>`)
}

func TestEncodeCallTypes(t *testing.T) {
	b, err := EncodeCall("d.multicall2", "", "main", int(7), int64(1<<40), true, false, []byte("hi"), []any{"a", int64(2)})
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{
		"<methodName>d.multicall2</methodName>",
		"<value><string></string></value>",
		"<value><string>main</string></value>",
		"<value><i4>7</i4></value>",
		"<value><i8>1099511627776</i8></value>",
		"<value><boolean>1</boolean></value>",
		"<value><boolean>0</boolean></value>",
		"<value><base64>aGk=</base64></value>",
		"<array><data><value><string>a</string></value><value><i4>2</i4></value></data></array>",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in %s", want, s)
		}
	}
}

func TestEncodeUnsupported(t *testing.T) {
	if _, err := EncodeCall("m", 1.5); err == nil {
		t.Fatal("expected error for float64")
	}
}

func TestRoundTrip(t *testing.T) {
	cases := []struct {
		name string
		arg  any
		want any
	}{
		{"string", "hello", "hello"},
		{"int", int(42), int64(42)},
		{"int64 big", int64(1) << 40, int64(1) << 40},
		{"negative", int64(-5), int64(-5)},
		{"true", true, true},
		{"false", false, false},
		{"bytes", []byte{0, 1, 2, 255}, []byte{0, 1, 2, 255}},
		{"array", []any{"a", int64(1), true, []any{"n"}}, []any{"a", int64(1), true, []any{"n"}}},
		{"empty array", []any{}, []any{}},
		{"empty string", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			enc, err := EncodeCall("m", c.arg)
			if err != nil {
				t.Fatal(err)
			}
			// A call's param value decodes the same as a response value.
			s := string(enc)
			i := strings.Index(s, "<param>") + len("<param>")
			j := strings.Index(s, "</param>")
			got, err := DecodeResponse(resp(s[i:j][len("<value>") : len(s[i:j])-len("</value>")]))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got %#v want %#v", got, c.want)
			}
		})
	}
}

func TestDecodeScalars(t *testing.T) {
	cases := []struct {
		in   string
		want any
	}{
		{"<i8>9007199254740993</i8>", int64(9007199254740993)},
		{"<i4>-3</i4>", int64(-3)},
		{"<int>12</int>", int64(12)},
		{"<double>2.5</double>", 2.5},
		{"<boolean>1</boolean>", true},
		{"<boolean>0</boolean>", false},
		{"<string>x</string>", "x"},
		{"plain text", "plain text"},
		{"", ""},
		{"<string/>", ""},
		{"<base64>aGk=</base64>", []byte("hi")},
		{"  <i4> 7 </i4>  ", int64(7)},
	}
	for _, c := range cases {
		got, err := DecodeResponse(resp(c.in))
		if err != nil {
			t.Errorf("%q: %v", c.in, err)
			continue
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q: got %#v want %#v", c.in, got, c.want)
		}
	}
}

func TestDecodeStructAndNested(t *testing.T) {
	got, err := DecodeResponse(resp(`<struct>
	<member><name>a</name><value><i8>1</i8></value></member>
	<member><name>b</name><value><array><data><value>x</value><value><i4>2</i4></value></data></array></value></member>
	</struct>`))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"a": int64(1), "b": []any{"x", int64(2)}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v", got)
	}
}

func TestFault(t *testing.T) {
	body := []byte(`<?xml version="1.0"?><methodResponse><fault><value><struct>
	<member><name>faultCode</name><value><i4>-506</i4></value></member>
	<member><name>faultString</name><value><string>Method 'x' not defined</string></value></member>
	</struct></value></fault></methodResponse>`)
	_, err := DecodeResponse(body)
	var f *Fault
	if !errors.As(err, &f) {
		t.Fatalf("want *Fault, got %v", err)
	}
	if f.Code != -506 || f.Message != "Method 'x' not defined" {
		t.Fatalf("fault = %+v", f)
	}
}

func TestSpecialCharsSurvive(t *testing.T) {
	in := "a <b> & \"c\" 'd'\nline2\ttab"
	enc, err := EncodeCall("m", in)
	if err != nil {
		t.Fatal(err)
	}
	s := string(enc)
	i := strings.Index(s, "<string>") + len("<string>")
	j := strings.Index(s, "</string>")
	got, err := DecodeResponse(resp("<string>" + s[i:j] + "</string>"))
	if err != nil {
		t.Fatal(err)
	}
	if got != in {
		t.Fatalf("got %q want %q", got, in)
	}
}

func TestTruncatedAndGarbage(t *testing.T) {
	full := string(resp(`<array><data><value><i4>1</i4></value><value><string>abc</string></value></data></array>`))
	for n := 0; n < len(full); n++ {
		// Must never panic; every strict prefix must be an error.
		if _, err := DecodeResponse([]byte(full[:n])); err == nil {
			t.Fatalf("prefix of %d bytes decoded without error", n)
		}
	}
	for _, bad := range []string{"", "not xml", "<methodResponse></methodResponse>", `<methodResponse><params><param><value><i4>x</i4></value></param></params></methodResponse>`} {
		if _, err := DecodeResponse([]byte(bad)); err == nil {
			t.Errorf("%q: expected error", bad)
		}
	}
}

func TestInvalidCharactersDoNotFailTheResponse(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{"control char", "a\x01b", "ab"},
		{"stray 0xff", "a\xffb", "a�b"},
		{"both", "x\x01y\xffz\x00", "xy�z"},
		{"keeps tab newline cr", "a\tb\nc\r", "a\tb\nc\n"}, // XML turns a raw CR into LF,
		{"decimal reference", "a&#1;b", "ab"},
		{"hex reference", "a&#x0B;b&#xFFFE;c", "abc"},
		{"legal reference kept", "a&#65;&#x9;b", "aA\tb"},
		{"named entity kept", "a&amp;b", "a&b"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := DecodeResponse(resp("<string>" + c.in + "</string>"))
			if err != nil {
				t.Fatal(err)
			}
			if got != c.want {
				t.Fatalf("got %q want %q", got, c.want)
			}
		})
	}
	// One bad name must not spoil the rest of a list.
	got, err := DecodeResponse(resp("<array><data><value>ok</value><value>bad\x01\xff</value><value><i8>5</i8></value></data></array>"))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []any{"ok", "bad�", int64(5)}) {
		t.Fatalf("got %#v", got)
	}
}
