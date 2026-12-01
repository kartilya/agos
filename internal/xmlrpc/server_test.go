package xmlrpc

import (
	"errors"
	"reflect"
	"testing"
)

func TestDecodeCallRoundTrip(t *testing.T) {
	args := []any{"", "main", int64(1 << 40), true, []byte("raw"), []any{"a", int64(2)}}
	body, err := EncodeCall("d.multicall2", args...)
	if err != nil {
		t.Fatal(err)
	}
	method, got, err := DecodeCall(body)
	if err != nil {
		t.Fatal(err)
	}
	if method != "d.multicall2" {
		t.Errorf("method = %q", method)
	}
	if !reflect.DeepEqual(got, args) {
		t.Errorf("args = %#v, want %#v", got, args)
	}
}

func TestDecodeCallNoParams(t *testing.T) {
	body, _ := EncodeCall("system.listMethods")
	method, args, err := DecodeCall(body)
	if err != nil || method != "system.listMethods" || len(args) != 0 {
		t.Fatalf("got %q %v %v", method, args, err)
	}
}

func TestDecodeCallRejectsGarbage(t *testing.T) {
	for _, in := range []string{
		"", "not xml", "<methodResponse></methodResponse>",
		"<methodCall><methodName>x</methodName><params><param><value><string>a",
	} {
		if _, _, err := DecodeCall([]byte(in)); err == nil {
			t.Errorf("DecodeCall(%q) succeeded", in)
		}
	}
}

func TestEncodeResponseRoundTrip(t *testing.T) {
	want := []any{[]any{"a<b>&", int64(5), true}, "x"}
	body, err := EncodeResponse(want)
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeResponse(body)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v, want %#v", got, want)
	}
	if _, err := EncodeResponse(struct{}{}); err == nil {
		t.Error("unsupported type accepted")
	}
}

func TestEncodeFaultRoundTrip(t *testing.T) {
	_, err := DecodeResponse(EncodeFault(-506, "Method not defined <x>"))
	var f *Fault
	if !errors.As(err, &f) || f.Code != -506 || f.Message != "Method not defined <x>" {
		t.Fatalf("err = %v", err)
	}
}
