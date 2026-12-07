package agent

import (
	"encoding/base64"
	"reflect"
	"strings"
)

type Role string

const (
	System    Role = "system"
	User      Role = "user"
	Assistant Role = "assistant"
	Tools     Role = "tool"
)

type ToolDefinition struct {
	Name        string
	Description string
	InputSchema string
}

type ToolCall struct {
	ID        string
	Name      string
	Arguments string
}

// PartKind identifies the payload variant carried by a Part.
type PartKind string

const (
	PartText     PartKind = "text"
	PartImage    PartKind = "image"
	PartAudio    PartKind = "audio"
	PartFile     PartKind = "file"
	PartThinking PartKind = "thinking"
)

// Part represents a typed content block inside a multimodal or structured Message.
type Part struct {
	Kind      PartKind          `json:"kind"`
	Text      string            `json:"text,omitempty"`
	URL       string            `json:"url,omitempty"`
	Data      []byte            `json:"data,omitempty"`
	MediaType string            `json:"media_type,omitempty"`
	Name      string            `json:"name,omitempty"`
	Detail    string            `json:"detail,omitempty"`
	Ref       *OffloadReference `json:"ref,omitempty"`
}

func TextPart(text string) Part {
	return Part{Kind: PartText, Text: text}
}

func ThinkingPart(text string) Part {
	return Part{Kind: PartThinking, Text: text}
}

func ImageURLPart(url, mediaType string) Part {
	return Part{Kind: PartImage, URL: url, MediaType: mediaType}
}

func ImageDataPart(data []byte, mediaType string) Part {
	return Part{Kind: PartImage, Data: append([]byte(nil), data...), MediaType: mediaType}
}

func AudioDataPart(data []byte, mediaType string) Part {
	return Part{Kind: PartAudio, Data: append([]byte(nil), data...), MediaType: mediaType}
}

func FileDataPart(name string, data []byte, mediaType string) Part {
	return Part{Kind: PartFile, Name: name, Data: append([]byte(nil), data...), MediaType: mediaType}
}

// Message uses core's Content field for plain text, Parts for multimodal or
// thinking blocks, and the shared tool call representation.
type Message struct {
	ID         string
	Role       Role
	Content    string
	Parts      []Part
	Calls      []ToolCall
	ReplyTo    string
	IsError    bool
	References []OffloadReference
	Labels     []Label
}

// PlainText returns concatenated PartText blocks if present, falling back to Content.
func (m Message) PlainText() string {
	if len(m.Parts) == 0 {
		return m.Content
	}
	var b strings.Builder
	for _, part := range m.Parts {
		if part.Kind == PartText && part.Text != "" {
			b.WriteString(part.Text)
		}
	}
	if b.Len() > 0 {
		return b.String()
	}
	return m.Content
}

func (m Message) hasMediaParts() bool {
	for _, part := range m.Parts {
		if part.Kind == PartImage || part.Kind == PartAudio || part.Kind == PartFile {
			return true
		}
	}
	return false
}

func validatePart(part Part) error {
	switch part.Kind {
	case PartText, PartThinking:
		if part.Text == "" && part.Ref == nil {
			return ErrInput
		}
	case PartImage, PartAudio, PartFile:
		if part.URL == "" && len(part.Data) == 0 && part.Ref == nil {
			return ErrInput
		}
	default:
		return ErrInput
	}
	return nil
}

// Base64 returns the base64-encoded payload of Data, or empty string if Data is empty.
func (p Part) Base64() string {
	if len(p.Data) == 0 {
		return ""
	}
	return base64.StdEncoding.EncodeToString(p.Data)
}

// DataURI returns a RFC 2397 data URI when Data is present, or URL otherwise.
func (p Part) DataURI() string {
	if len(p.Data) > 0 {
		mediaType := p.MediaType
		if mediaType == "" {
			mediaType = "application/octet-stream"
		}
		return "data:" + mediaType + ";base64," + base64.StdEncoding.EncodeToString(p.Data)
	}
	return p.URL
}

// ParseDataURI parses a "data:<mediatype>;base64,<payload>" URI.
func ParseDataURI(raw string) (mediaType string, data []byte, ok bool) {
	if !strings.HasPrefix(raw, "data:") {
		return "", nil, false
	}
	rest := strings.TrimPrefix(raw, "data:")
	comma := strings.IndexByte(rest, ',')
	if comma < 0 {
		return "", nil, false
	}
	meta, payload := rest[:comma], rest[comma+1:]
	if !strings.HasSuffix(meta, ";base64") {
		return "", nil, false
	}
	mediaType = strings.TrimSuffix(meta, ";base64")
	decoded, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return "", nil, false
	}
	return mediaType, decoded, true
}

func normalizePart(part Part) (Part, error) {
	if strings.HasPrefix(part.URL, "data:") && len(part.Data) == 0 {
		mediaType, data, ok := ParseDataURI(part.URL)
		if !ok {
			return Part{}, ErrInput
		}
		part.Data = data
		if part.MediaType == "" {
			part.MediaType = mediaType
		}
		part.URL = ""
	}
	if err := validatePart(part); err != nil {
		return Part{}, err
	}
	return part, nil
}

// clone provides independent snapshots, including nested slices and maps.
func clone[T any](value T) T {
	return cloneValue(reflect.ValueOf(&value).Elem()).Interface().(T)
}

func cloneValue(value reflect.Value) reflect.Value {
	switch value.Kind() {
	case reflect.Pointer:
		if value.IsNil() {
			return value
		}
		result := reflect.New(value.Type().Elem())
		result.Elem().Set(cloneValue(value.Elem()))
		return result
	case reflect.Interface:
		if value.IsNil() {
			return value
		}
		result := reflect.New(value.Type()).Elem()
		result.Set(cloneValue(value.Elem()))
		return result
	case reflect.Slice:
		if value.IsNil() {
			return value
		}
		result := reflect.MakeSlice(value.Type(), value.Len(), value.Len())
		for i := 0; i < value.Len(); i++ {
			result.Index(i).Set(cloneValue(value.Index(i)))
		}
		return result
	case reflect.Map:
		if value.IsNil() {
			return value
		}
		result := reflect.MakeMapWithSize(value.Type(), value.Len())
		iterator := value.MapRange()
		for iterator.Next() {
			result.SetMapIndex(iterator.Key(), cloneValue(iterator.Value()))
		}
		return result
	case reflect.Struct:
		result := reflect.New(value.Type()).Elem()
		result.Set(value)
		for i := 0; i < value.NumField(); i++ {
			if value.Type().Field(i).IsExported() {
				result.Field(i).Set(cloneValue(value.Field(i)))
			}
		}
		return result
	default:
		return value
	}
}
