package rutorrent

import (
	"fmt"
	"strings"
	"testing"
)

func ps(s string) string { return fmt.Sprintf(`s:%d:"%s";`, len(s), s) }

func TestUnserializeScalars(t *testing.T) {
	cases := []struct {
		in   string
		want any
	}{
		{`N;`, nil},
		{`b:1;`, true},
		{`b:0;`, false},
		{`i:-42;`, int64(-42)},
		{`d:1.5;`, 1.5},
		{ps("héllo"), "héllo"},
		{ps(`a "quoted"; thing`), `a "quoted"; thing`},
		{ps(""), ""},
	}
	for _, c := range cases {
		got, err := Unserialize([]byte(c.in))
		if err != nil || got != c.want {
			t.Errorf("%q: got %v, %v want %v", c.in, got, err, c.want)
		}
	}
}

func TestUnserializeByteLengths(t *testing.T) {
	if _, err := Unserialize([]byte(`s:5:"héllo";`)); err == nil {
		t.Error("a character count where bytes belong must be refused")
	}
	if _, err := Unserialize([]byte(`s:6:"héllo";`)); err != nil {
		t.Error(err)
	}
}

func TestUnserializeArrayAndObject(t *testing.T) {
	in := `a:3:{i:0;s:1:"a";s:1:"k";a:1:{i:5;N;}i:2;b:1;}`
	v, err := Unserialize([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	a := v.(*Array)
	if a.Len() != 3 || a.Keys[0] != int64(0) || a.Keys[1] != "k" || a.Keys[2] != int64(2) {
		t.Fatalf("%+v", a)
	}
	inner := a.Values[1].(*Array)
	if inner.Len() != 1 || inner.Keys[0] != int64(5) || inner.Values[0] != nil {
		t.Fatalf("%+v", inner)
	}
	if got, ok := a.Get("k"); !ok || got != inner {
		t.Error("Get by string key")
	}

	obj := "O:3:\"Foo\":2:{s:4:\"\x00*\x00a\";i:1;s:9:\"\x00Foo\x00priv\";s:1:\"x\";}"
	v, err = Unserialize([]byte(obj))
	if err != nil {
		t.Fatal(err)
	}
	o := v.(*Object)
	if o.Class != "Foo" {
		t.Error(o.Class)
	}
	if got, _ := o.Props.Get("a"); got != int64(1) {
		t.Errorf("protected prefix not stripped: %v", got)
	}
	if got, _ := o.Props.Get("priv"); got != "x" {
		t.Errorf("private prefix not stripped: %v", got)
	}
}

func TestUnserializeRefuses(t *testing.T) {
	deep := strings.Repeat(`a:1:{i:0;`, 40) + `N;` + strings.Repeat(`}`, 40)
	bad := []string{
		``, `x`, `i:`, `i:1`, `s:3:"ab";`, `s:-1:"";`, `s:99999999999:"a";`,
		`a:2:{i:0;N;}`, `a:99999999:{}`, `a:1:{N;N;}`, `a:1:{d:1;N;}`, `R:1;`, `r:1;`,
		`C:3:"Foo":0:{}`, `O:3:"Foo":1:{i:0;N;`, `b:2;`, `N;trailing`, deep,
	}
	for _, in := range bad {
		if _, err := Unserialize([]byte(in)); err == nil {
			t.Errorf("%.40q: expected an error", in)
		}
	}
	ok := strings.Repeat(`a:1:{i:0;`, 32) + `N;` + strings.Repeat(`}`, 32)
	if _, err := Unserialize([]byte(ok)); err != nil {
		t.Errorf("depth 32 allowed: %v", err)
	}
}

func FuzzUnserialize(f *testing.F) {
	for _, s := range []string{
		`N;`, `b:1;`, `i:-5;`, `d:1.5;`, `s:3:"abc";`, `a:1:{i:0;s:1:"a";}`,
		"O:3:\"Foo\":1:{s:4:\"\x00*\x00a\";i:1;}", `a:2:{i:0;a:0:{}i:1;N;}`, `R:1;`, `s:99999999999:"a";`,
		`a:99999999:{}`, `O:12:"rRSSMetaList":1:{s:3:"lst";a:0:{}}`,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = Unserialize(data)
	})
}
