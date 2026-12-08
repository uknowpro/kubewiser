package reviewbundle

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"

	strictjson "sigs.k8s.io/json"
)

func strictJSON[T any](data []byte, target *T) error {
	// Canonical settings and saved metadata can use the Kubernetes decoder in
	// one pass. Keep legacy case-insensitive field lookup and safe diagnostics
	// on the fallback path. Bound the strict decoder's collected diagnostics.
	if len(data) <= maxSettings {
		var decoded T
		issues, err := strictjson.UnmarshalStrict(data, &decoded)
		if err == nil && len(issues) == 0 {
			*target = decoded
			return nil
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return reviewJSONError(err)
	}
	if len(bytes.Trim(data[decoder.InputOffset():], " \t\r\n")) != 0 {
		return fmt.Errorf("expected one JSON document")
	}
	return uniqueJSONFields(data)
}

func reviewJSONError(err error) error {
	var syntax *json.SyntaxError
	var field *json.UnmarshalTypeError
	switch {
	case errors.As(err, &syntax):
		return fmt.Errorf("syntax error at byte %d", syntax.Offset)
	case errors.As(err, &field):
		return fmt.Errorf("invalid type at byte %d for field %q", field.Offset, field.Field)
	case strings.HasPrefix(err.Error(), "json: unknown field "):
		return fmt.Errorf("unknown field")
	default:
		return fmt.Errorf("invalid JSON value")
	}
}

// Use the same case folding as encoding/json's struct field lookup, so a
// differently cased spelling also cannot assign the same field twice.
func uniqueJSONFields(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	return checkJSONFields(decoder, nil)
}

func checkJSONFields(decoder *json.Decoder, path []string) error {
	token, err := decoder.Token()
	if err != nil {
		return reviewJSONError(err)
	}
	switch token {
	case json.Delim('{'):
		keys := make(map[string]struct{})
		for decoder.More() {
			token, err := decoder.Token()
			if err != nil {
				return reviewJSONError(err)
			}
			key := token.(string)
			field := append(path, key)
			folded := foldJSONKey(key)
			if _, exists := keys[folded]; exists {
				return fmt.Errorf("duplicate field %q", jsonPointer(field))
			}
			keys[folded] = struct{}{}
			if err := checkJSONFields(decoder, field); err != nil {
				return err
			}
		}
	case json.Delim('['):
		for i := 0; decoder.More(); i++ {
			if err := checkJSONFields(decoder, append(path, strconv.Itoa(i))); err != nil {
				return err
			}
		}
	default:
		return nil
	}
	if _, err := decoder.Token(); err != nil {
		return reviewJSONError(err)
	}
	return nil
}

func foldJSONKey(key string) string {
	return strings.Map(func(r rune) rune {
		if r > unicode.MaxASCII {
			// Match the Unicode folding used by the standard JSON decoder.
			for {
				next := unicode.SimpleFold(r)
				if next <= r {
					r = next
					break
				}
				r = next
			}
		}
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, key)
}

func jsonPointer(path []string) string {
	var pointer strings.Builder
	for _, component := range path {
		pointer.WriteByte('/')
		component = strings.ReplaceAll(component, "~", "~0")
		pointer.WriteString(strings.ReplaceAll(component, "/", "~1"))
	}
	return pointer.String()
}
