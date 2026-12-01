// Package rutorrent reads the files ruTorrent's RSS plugin keeps (PHP
// serialized) and turns its filters into followed shows.
package rutorrent

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

const maxDepth = 32

// Array is a PHP array: keys (int64 or string) and values, in file order.
type Array struct {
	Keys   []any
	Values []any
}

// Len is the number of entries.
func (a *Array) Len() int { return len(a.Keys) }

// Get returns the value under a string key.
func (a *Array) Get(key string) (any, bool) {
	for i, k := range a.Keys {
		if s, ok := k.(string); ok && s == key {
			return a.Values[i], true
		}
	}
	return nil, false
}

// Object is a PHP object. Property names have their private and protected
// prefixes removed.
type Object struct {
	Class string
	Props *Array
}

// Unserialize reads PHP's serialize() format: N, b, i, d, s, a and O. It
// refuses references (R, r), C and anything nested deeper than 32 levels, and
// never panics.
func Unserialize(data []byte) (any, error) {
	p := &parser{b: data}
	v, err := p.value(0)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(string(p.b[p.i:])) != "" {
		return nil, errors.New("php: data after the value")
	}
	return v, nil
}

type parser struct {
	b []byte
	i int
}

func (p *parser) fail(msg string) error { return fmt.Errorf("php: %s at byte %d", msg, p.i) }

func (p *parser) expect(c byte) error {
	if p.i >= len(p.b) || p.b[p.i] != c {
		return p.fail(fmt.Sprintf("expected %q", c))
	}
	p.i++
	return nil
}

// until reads up to (not including) the next c and steps past it.
func (p *parser) until(c byte) (string, error) {
	for j := p.i; j < len(p.b); j++ {
		if p.b[j] == c {
			s := string(p.b[p.i:j])
			p.i = j + 1
			return s, nil
		}
		if j-p.i > 64 {
			break
		}
	}
	return "", p.fail("unterminated number")
}

func (p *parser) count() (int, error) {
	s, err := p.until(':')
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0, p.fail("bad length")
	}
	return n, nil
}

func (p *parser) str() (string, error) {
	n, err := p.count()
	if err != nil {
		return "", err
	}
	if err := p.expect('"'); err != nil {
		return "", err
	}
	if n > len(p.b)-p.i {
		return "", p.fail("string runs past the end")
	}
	s := string(p.b[p.i : p.i+n])
	p.i += n
	return s, p.expect('"')
}

func (p *parser) value(depth int) (any, error) {
	if depth > maxDepth {
		return nil, p.fail("nested too deep")
	}
	if p.i >= len(p.b) {
		return nil, p.fail("unexpected end")
	}
	t := p.b[p.i]
	p.i++
	if t == 'N' {
		return nil, p.expect(';')
	}
	if err := p.expect(':'); err != nil {
		return nil, err
	}
	switch t {
	case 'b':
		s, err := p.until(';')
		if err != nil {
			return nil, err
		}
		switch s {
		case "0":
			return false, nil
		case "1":
			return true, nil
		}
		return nil, p.fail("bad boolean")
	case 'i':
		s, err := p.until(';')
		if err != nil {
			return nil, err
		}
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return nil, p.fail("bad integer")
		}
		return n, nil
	case 'd':
		s, err := p.until(';')
		if err != nil {
			return nil, err
		}
		switch s {
		case "INF":
			return math.Inf(1), nil
		case "-INF":
			return math.Inf(-1), nil
		case "NAN":
			return math.NaN(), nil
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return nil, p.fail("bad number")
		}
		return f, nil
	case 's':
		s, err := p.str()
		if err != nil {
			return nil, err
		}
		return s, p.expect(';')
	case 'a':
		return p.array(depth, true)
	case 'O':
		class, err := p.str()
		if err != nil {
			return nil, err
		}
		if err := p.expect(':'); err != nil {
			return nil, err
		}
		props, err := p.array(depth, false)
		if err != nil {
			return nil, err
		}
		a := props.(*Array)
		for i, k := range a.Keys {
			if s, ok := k.(string); ok && strings.HasPrefix(s, "\x00") {
				if j := strings.IndexByte(s[1:], 0); j >= 0 {
					a.Keys[i] = s[j+2:]
				}
			}
		}
		return &Object{Class: class, Props: a}, nil
	}
	return nil, p.fail(fmt.Sprintf("unsupported type %q", t))
}

// array reads N:{key;value...}. The count is checked against what is left, so
// a huge count cannot make a huge allocation.
func (p *parser) array(depth int, _ bool) (any, error) {
	n, err := p.count()
	if err != nil {
		return nil, err
	}
	if err := p.expect('{'); err != nil {
		return nil, err
	}
	if n > len(p.b)-p.i {
		return nil, p.fail("more entries than data")
	}
	// Reserve only what the bytes left could hold (an entry takes at least 8,
	// "i:0;i:0;"); append grows past it if the count was honest.
	reserve := min(n, (len(p.b)-p.i)/8, 1024)
	a := &Array{Keys: make([]any, 0, reserve), Values: make([]any, 0, reserve)}
	for k := 0; k < n; k++ {
		key, err := p.value(depth + 1)
		if err != nil {
			return nil, err
		}
		switch key.(type) {
		case int64, string:
		default:
			return nil, p.fail("array key must be an integer or a string")
		}
		v, err := p.value(depth + 1)
		if err != nil {
			return nil, err
		}
		a.Keys = append(a.Keys, key)
		a.Values = append(a.Values, v)
	}
	return a, p.expect('}')
}
