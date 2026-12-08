// Package llmerror reads provider error fields for classification. Never return
// the fields themselves to callers: they may contain private request data.
package llmerror

import (
	"encoding/json"
	"strings"
)

type Detail struct {
	Code      json.RawMessage `json:"code"`
	Type      string          `json:"type"`
	Message   string          `json:"message"`
	Retryable *bool           `json:"retryable"`
}

func (d Detail) CodeValue() string {
	if len(d.Code) == 0 || string(d.Code) == "null" {
		return ""
	}
	var code string
	if json.Unmarshal(d.Code, &code) == nil {
		return code
	}
	return string(d.Code)
}

// BlocksRetry recognizes an explicit veto or billing rejection, including
// gateways that flatten the upstream quota code into their message.
func (d Detail) BlocksRetry() bool {
	if d.Retryable != nil && !*d.Retryable {
		return true
	}
	for _, field := range []string{d.Type, d.CodeValue(), d.Message} {
		field = strings.ToLower(strings.ReplaceAll(field, "_", " "))
		for _, marker := range []string{"insufficient quota", "quota exceeded", "quota exhausted", "exceeded your current quota", "billing", "credit balance", "insufficient credits", "insufficient balance"} {
			if strings.Contains(field, marker) {
				return true
			}
		}
	}
	return false
}
