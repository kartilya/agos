// Package xmlrpc encodes XML-RPC calls and decodes responses. It covers the
// types rtorrent uses and decodes with a streaming token reader.
package xmlrpc

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Fault is an XML-RPC fault returned by the server.
type Fault struct {
	Code    int
	Message string
}

func (f *Fault) Error() string {
	return fmt.Sprintf("xmlrpc fault %d: %s", f.Code, f.Message)
}

// UserText is the server's own sentence, which is what a person is shown.
func (f *Fault) UserText() string { return f.Message }

// EncodeCall builds a methodCall document. Supported argument types are
// string, int, int64, bool, []byte (base64) and []any.
func EncodeCall(method string, args ...any) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0"?><methodCall><methodName>`)
	if err := escape(&b, method); err != nil {
		return nil, err
	}
	b.WriteString(`</methodName><params>`)
	for _, a := range args {
		b.WriteString(`<param>`)
		if err := encodeValue(&b, a); err != nil {
			return nil, err
		}
		b.WriteString(`</param>`)
	}
	b.WriteString(`</params></methodCall>`)
	return b.Bytes(), nil
}

func escape(b *bytes.Buffer, s string) error {
	return xml.EscapeText(b, []byte(s))
}

func encodeValue(b *bytes.Buffer, v any) error {
	b.WriteString(`<value>`)
	switch x := v.(type) {
	case string:
		b.WriteString(`<string>`)
		if err := escape(b, x); err != nil {
			return err
		}
		b.WriteString(`</string>`)
	case int:
		writeInt(b, int64(x))
	case int64:
		writeInt(b, x)
	case bool:
		if x {
			b.WriteString(`<boolean>1</boolean>`)
		} else {
			b.WriteString(`<boolean>0</boolean>`)
		}
	case []byte:
		b.WriteString(`<base64>` + base64.StdEncoding.EncodeToString(x) + `</base64>`)
	case []any:
		b.WriteString(`<array><data>`)
		for _, e := range x {
			if err := encodeValue(b, e); err != nil {
				return err
			}
		}
		b.WriteString(`</data></array>`)
	case map[string]any:
		// Members in name order, so one value always encodes the same way.
		names := make([]string, 0, len(x))
		for k := range x {
			names = append(names, k)
		}
		sort.Strings(names)
		b.WriteString(`<struct>`)
		for _, k := range names {
			b.WriteString(`<member><name>`)
			if err := escape(b, k); err != nil {
				return err
			}
			b.WriteString(`</name>`)
			if err := encodeValue(b, x[k]); err != nil {
				return err
			}
			b.WriteString(`</member>`)
		}
		b.WriteString(`</struct>`)
	default:
		return fmt.Errorf("xmlrpc: unsupported argument type %T", v)
	}
	b.WriteString(`</value>`)
	return nil
}

func writeInt(b *bytes.Buffer, n int64) {
	tag := "i4"
	if n > math.MaxInt32 || n < math.MinInt32 {
		tag = "i8"
	}
	fmt.Fprintf(b, "<%s>%d</%s>", tag, n, tag)
}

// DecodeResponse parses a methodResponse. The result is one of string, int64,
// bool, float64, []byte, []any or map[string]any. A fault is returned as a
// *Fault error.
func DecodeResponse(body []byte) (any, error) {
	dec := xml.NewDecoder(bytes.NewReader(sanitize(body)))
	if _, err := nextStart(dec, "methodResponse"); err != nil {
		return nil, err
	}
	kind, err := nextStart(dec, "")
	if err != nil {
		return nil, err
	}
	var result any
	switch kind {
	case "params":
		if _, err := nextStart(dec, "param"); err != nil {
			return nil, err
		}
		if _, err := nextStart(dec, "value"); err != nil {
			return nil, err
		}
		if result, err = parseValue(dec); err != nil {
			return nil, err
		}
	case "fault":
		if _, err := nextStart(dec, "value"); err != nil {
			return nil, err
		}
		fv, err := parseValue(dec)
		if err != nil {
			return nil, err
		}
		m, _ := fv.(map[string]any)
		code, _ := m["faultCode"].(int64)
		msg, _ := m["faultString"].(string)
		result = &Fault{Code: int(code), Message: msg}
	default:
		return nil, fmt.Errorf("xmlrpc: unexpected <%s> in response", kind)
	}
	// Read to the end so a truncated document is an error.
	for {
		_, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("xmlrpc: %w", err)
		}
	}
	if f, ok := result.(*Fault); ok {
		return nil, f
	}
	return result, nil
}

// nextStart returns the name of the next start element; if want is not empty
// the element must have that name.
func nextStart(dec *xml.Decoder, want string) (string, error) {
	for {
		tok, err := dec.Token()
		if err != nil {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return "", fmt.Errorf("xmlrpc: %w", err)
		}
		if se, ok := tok.(xml.StartElement); ok {
			if want != "" && se.Name.Local != want {
				return "", fmt.Errorf("xmlrpc: expected <%s>, found <%s>", want, se.Name.Local)
			}
			return se.Name.Local, nil
		}
	}
}

// parseValue reads the rest of a <value> whose start tag was consumed.
func parseValue(dec *xml.Decoder) (any, error) {
	var text strings.Builder
	var result any
	typed := false
	for {
		tok, err := dec.Token()
		if err != nil {
			return nil, unexpected(err)
		}
		switch t := tok.(type) {
		case xml.CharData:
			text.Write(t)
		case xml.StartElement:
			if typed {
				return nil, errors.New("xmlrpc: more than one type element in <value>")
			}
			if result, err = parseTyped(dec, t.Name.Local); err != nil {
				return nil, err
			}
			typed = true
		case xml.EndElement:
			if typed {
				return result, nil
			}
			return text.String(), nil
		}
	}
}

func unexpected(err error) error {
	if err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	return fmt.Errorf("xmlrpc: %w", err)
}

// readText collects character data up to the end of the current element.
func readText(dec *xml.Decoder) (string, error) {
	var sb strings.Builder
	for {
		tok, err := dec.Token()
		if err != nil {
			return "", unexpected(err)
		}
		switch t := tok.(type) {
		case xml.CharData:
			sb.Write(t)
		case xml.StartElement:
			return "", fmt.Errorf("xmlrpc: unexpected <%s>", t.Name.Local)
		case xml.EndElement:
			return sb.String(), nil
		}
	}
}

func parseTyped(dec *xml.Decoder, name string) (any, error) {
	switch name {
	case "array":
		out := []any{}
		for {
			tok, err := dec.Token()
			if err != nil {
				return nil, unexpected(err)
			}
			switch t := tok.(type) {
			case xml.StartElement:
				if t.Name.Local == "value" {
					v, err := parseValue(dec)
					if err != nil {
						return nil, err
					}
					out = append(out, v)
				}
			case xml.EndElement:
				if t.Name.Local == "array" {
					return out, nil
				}
			}
		}
	case "struct":
		out := map[string]any{}
		for {
			tok, err := dec.Token()
			if err != nil {
				return nil, unexpected(err)
			}
			switch t := tok.(type) {
			case xml.StartElement:
				if t.Name.Local == "member" {
					k, v, err := parseMember(dec)
					if err != nil {
						return nil, err
					}
					out[k] = v
				}
			case xml.EndElement:
				if t.Name.Local == "struct" {
					return out, nil
				}
			}
		}
	}

	s, err := readText(dec)
	if err != nil {
		return nil, err
	}
	switch name {
	case "string", "dateTime.iso8601":
		return s, nil
	case "i4", "i8", "int":
		n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
		if err != nil {
			return nil, fmt.Errorf("xmlrpc: bad <%s> %q", name, s)
		}
		return n, nil
	case "boolean":
		switch strings.TrimSpace(s) {
		case "1":
			return true, nil
		case "0":
			return false, nil
		}
		return nil, fmt.Errorf("xmlrpc: bad <boolean> %q", s)
	case "double":
		f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		if err != nil {
			return nil, fmt.Errorf("xmlrpc: bad <double> %q", s)
		}
		return f, nil
	case "base64":
		clean := strings.Join(strings.Fields(s), "")
		b, err := base64.StdEncoding.DecodeString(clean)
		if err != nil {
			return nil, fmt.Errorf("xmlrpc: bad <base64>: %w", err)
		}
		return b, nil
	case "nil":
		return nil, nil
	}
	return nil, fmt.Errorf("xmlrpc: unsupported type <%s>", name)
}

func parseMember(dec *xml.Decoder) (string, any, error) {
	var key string
	var val any
	for {
		tok, err := dec.Token()
		if err != nil {
			return "", nil, unexpected(err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "name":
				if key, err = readText(dec); err != nil {
					return "", nil, err
				}
			case "value":
				if val, err = parseValue(dec); err != nil {
					return "", nil, err
				}
			}
		case xml.EndElement:
			if t.Name.Local == "member" {
				return key, val, nil
			}
		}
	}
}

var charRef = regexp.MustCompile(`&#(?:[xX]([0-9a-fA-F]+)|([0-9]+));`)

// legalXMLChar reports whether r is allowed in an XML 1.0 document.
func legalXMLChar(r rune) bool {
	return r == 0x9 || r == 0xA || r == 0xD ||
		(r >= 0x20 && r <= 0xD7FF) ||
		(r >= 0xE000 && r <= 0xFFFD) ||
		(r >= 0x10000 && r <= 0x10FFFF)
}

// sanitize makes a body acceptable to encoding/xml. rtorrent copies torrent
// names, paths and messages into responses unchecked, and one bad byte would
// otherwise fail the whole listing. Invalid UTF-8 becomes U+FFFD; illegal
// control characters, raw or as numeric references, are dropped. A clean body
// is returned as is, without a copy.
func sanitize(body []byte) []byte {
	clean := utf8.Valid(body) && !bytes.Contains(body, []byte("&#"))
	if clean {
		for _, r := range string(body) {
			if !legalXMLChar(r) {
				clean = false
				break
			}
		}
	}
	if clean {
		return body
	}
	body = bytes.ToValidUTF8(body, []byte("\uFFFD"))
	body = bytes.Map(func(r rune) rune {
		if legalXMLChar(r) {
			return r
		}
		return -1
	}, body)
	return charRef.ReplaceAllFunc(body, func(m []byte) []byte {
		sub := charRef.FindSubmatch(m)
		var n uint64
		var err error
		if len(sub[1]) > 0 {
			n, err = strconv.ParseUint(string(sub[1]), 16, 32)
		} else {
			n, err = strconv.ParseUint(string(sub[2]), 10, 32)
		}
		if err == nil && legalXMLChar(rune(n)) {
			return m
		}
		return nil
	})
}
