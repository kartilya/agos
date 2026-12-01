package xmlrpc

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
)

// DecodeCall parses a methodCall document into its method name and
// parameters, typed as DecodeResponse types its values. It exists so a fake
// server can read what the client sent.
func DecodeCall(body []byte) (method string, args []any, err error) {
	dec := xml.NewDecoder(bytes.NewReader(sanitize(body)))
	if _, err := nextStart(dec, "methodCall"); err != nil {
		return "", nil, err
	}
	if _, err := nextStart(dec, "methodName"); err != nil {
		return "", nil, err
	}
	if method, err = readText(dec); err != nil {
		return "", nil, err
	}
	args = []any{}
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return method, args, nil
		}
		if err != nil {
			return "", nil, fmt.Errorf("xmlrpc: %w", err)
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == "value" {
			v, err := parseValue(dec)
			if err != nil {
				return "", nil, err
			}
			args = append(args, v)
		}
	}
}

// EncodeResponse builds a successful methodResponse. Supported types are the
// ones EncodeCall accepts.
func EncodeResponse(v any) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0"?><methodResponse><params><param>`)
	if err := encodeValue(&b, v); err != nil {
		return nil, err
	}
	b.WriteString(`</param></params></methodResponse>`)
	return b.Bytes(), nil
}

// EncodeFault builds a fault methodResponse.
func EncodeFault(code int, msg string) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, `<?xml version="1.0"?><methodResponse><fault><value><struct>`+
		`<member><name>faultCode</name><value><int>%d</int></value></member>`+
		`<member><name>faultString</name><value><string>`, code)
	escape(&b, msg)
	b.WriteString(`</string></value></member></struct></value></fault></methodResponse>`)
	return b.Bytes()
}
