package core2

import (
	"github.com/sofiworker/keel/agent/message"
	"github.com/sofiworker/keel/agent/tool"
	"reflect"
)

type Role = message.Role

const (
	System    = message.System
	User      = message.User
	Assistant = message.Assistant
	Tools     = message.Tool
)

type ToolCall = tool.Call
type ToolDefinition = tool.Definition

// Message uses core's Content field and the shared tool call representation.
type Message struct {
	ID         string
	Role       Role
	Content    string
	Calls      []ToolCall
	ReplyTo    string
	IsError    bool
	References []OffloadReference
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
