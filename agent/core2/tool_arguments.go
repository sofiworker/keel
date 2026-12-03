package core2

import (
	"bytes"
	"encoding/json"
	"io"
)

// Duplicate object keys are ambiguous for approval and execution adapters.
func validateArguments(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := validateJSONValue(decoder, 0); err != nil {
		return err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return ErrInput
	}
	return nil
}
func validateJSONValue(decoder *json.Decoder, depth int) error {
	if depth > 64 {
		return ErrInput
	}
	token, err := decoder.Token()
	if err != nil {
		return ErrInput
	}
	delimiter, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	keys := make(map[string]bool)
	for decoder.More() {
		if delimiter == '{' {
			key, err := decoder.Token()
			if err != nil {
				return ErrInput
			}
			name, ok := key.(string)
			if !ok || keys[name] {
				return ErrInput
			}
			keys[name] = true
		}
		if err := validateJSONValue(decoder, depth+1); err != nil {
			return err
		}
	}
	_, err = decoder.Token()
	if err != nil {
		return ErrInput
	}
	return nil
}
