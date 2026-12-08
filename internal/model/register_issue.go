package model

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
)

// RegisterIssue 最近一次注册里被拒绝的任务，或只产生警告的声明。
type RegisterIssue struct {
	Kind    string `json:"kind"` // rejected | warning
	JobCode string `json:"job_code,omitempty"`
	Code    string `json:"code"`
	Message string `json:"message,omitempty"`
}

// RegisterIssues 落在 instances.register_issues。空值写成 NULL。
type RegisterIssues []RegisterIssue

func (r RegisterIssues) Value() (driver.Value, error) {
	if len(r) == 0 {
		return nil, nil
	}
	return json.Marshal(r)
}

func (r *RegisterIssues) Scan(value any) error {
	if r == nil {
		return fmt.Errorf("register_issues: nil receiver")
	}
	if value == nil {
		*r = nil
		return nil
	}
	var raw []byte
	switch v := value.(type) {
	case []byte:
		raw = v
	case string:
		raw = []byte(v)
	default:
		return fmt.Errorf("register_issues: unsupported %T", value)
	}
	if len(raw) == 0 || string(raw) == "null" {
		*r = nil
		return nil
	}
	return json.Unmarshal(raw, r)
}
