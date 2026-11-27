// INPUT: bytes, encoding/json, errors/io/reflect/utf8, strictjson and kernel ABI/wire.
// OUTPUT: Private shared strict argument, identity and bounded response helpers.
// POS: [L4 extension] Helpers carry no service, tool-name dispatch or runtime lifecycle.
package utility

import (
	"encoding/json"
	"errors"
	"reflect"

	"github.com/QuincySx/Alva/platform/system/strictjson"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func missing(value any) bool {
	if value == nil {
		return true
	}
	v := reflect.ValueOf(value)
	switch v.Kind() {
	case reflect.Pointer, reflect.Func, reflect.Map, reflect.Slice, reflect.Interface, reflect.Chan:
		return v.IsNil()
	}
	return false
}

func actual(tool abi.Tool, e abi.ToolExecutionContext, call wire.ToolCall) error {
	if e.ActualTool != tool || call.ID == "" || e.CallID != call.ID || call.Name != tool.Name() {
		return errors.New("utility requires actual dispatched tool/call identity")
	}
	return nil
}
func decodeArgs[T any](raw json.RawMessage) (T, error) {
	return strictjson.DecodeObject[T](raw, strictjson.DecodeOptions{
		MaxBytes:   4096,
		RejectNull: true,
	})
}
func modelFailure(err error) error { return &abi.ToolFailedError{Reason: err.Error(), Cause: err} }
func respond(id string, body any, isError bool) (wire.ToolResult, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return wire.ToolResult{}, err
	}
	if len(data) > 16<<10 {
		return wire.ToolResult{}, errors.New("utility result metadata exceeds 16 KiB")
	}
	return wire.ToolResult{CallID: id, IsError: isError, Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: string(data)}}}, nil
}
