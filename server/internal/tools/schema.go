package tools

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"unicode/utf8"
)

// schema is the small subset of JSON Schema used for tool parameters: a flat
// object of string, integer, number and boolean properties. Anything richer is
// rejected when the manifest is loaded, so validation can be strict and simple.
type schema struct {
	properties map[string]*property
	required   []string
}

type property struct {
	Type        string   `json:"type"`
	Description string   `json:"description"`
	Enum        []any    `json:"enum"`
	MaxLength   *int     `json:"maxLength"`
	Minimum     *float64 `json:"minimum"`
	Maximum     *float64 `json:"maximum"`
}

const defaultMaxLength = 200

func parseSchema(raw json.RawMessage) (*schema, error) {
	var top struct {
		Type                 string               `json:"type"`
		Properties           map[string]*property `json:"properties"`
		Required             []string             `json:"required"`
		AdditionalProperties *bool                `json:"additionalProperties"`
	}
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil, err
	}
	if top.Type != "object" {
		return nil, errors.New(`type must be "object"`)
	}
	if top.AdditionalProperties != nil && *top.AdditionalProperties {
		return nil, errors.New("additionalProperties is not supported")
	}
	for name, p := range top.Properties {
		if p == nil {
			return nil, fmt.Errorf("property %q is empty", name)
		}
		switch p.Type {
		case "string", "integer", "number", "boolean":
		default:
			return nil, fmt.Errorf("property %q: unsupported type %q", name, p.Type)
		}
	}
	for _, r := range top.Required {
		if _, ok := top.Properties[r]; !ok {
			return nil, fmt.Errorf("required property %q is not declared", r)
		}
	}
	if top.Properties == nil {
		top.Properties = map[string]*property{}
	}
	return &schema{properties: top.Properties, required: top.Required}, nil
}

func (s *schema) validate(v any) error {
	obj, ok := v.(map[string]any)
	if !ok {
		return errors.New("arguments must be a JSON object")
	}
	for _, r := range s.required {
		if _, ok := obj[r]; !ok {
			return fmt.Errorf("missing %q", r)
		}
	}
	for name, val := range obj {
		p, ok := s.properties[name]
		if !ok {
			return fmt.Errorf("unexpected argument %q", name)
		}
		if err := p.validate(val); err != nil {
			return fmt.Errorf("%q: %w", name, err)
		}
	}
	return nil
}

func (p *property) validate(v any) error {
	switch p.Type {
	case "string":
		s, ok := v.(string)
		if !ok {
			return errors.New("must be a string")
		}
		limit := defaultMaxLength
		if p.MaxLength != nil {
			limit = *p.MaxLength
		}
		if utf8.RuneCountInString(s) > limit {
			return fmt.Errorf("longer than %d characters", limit)
		}
	case "integer", "number":
		f, ok := v.(float64)
		if !ok {
			return fmt.Errorf("must be a %s", p.Type)
		}
		if p.Type == "integer" && f != math.Trunc(f) {
			return errors.New("must be an integer")
		}
		if p.Minimum != nil && f < *p.Minimum {
			return fmt.Errorf("must be at least %v", *p.Minimum)
		}
		if p.Maximum != nil && f > *p.Maximum {
			return fmt.Errorf("must be at most %v", *p.Maximum)
		}
	case "boolean":
		if _, ok := v.(bool); !ok {
			return errors.New("must be a boolean")
		}
	}
	if len(p.Enum) > 0 {
		for _, e := range p.Enum {
			if e == v {
				return nil
			}
		}
		return errors.New("not one of the allowed values")
	}
	return nil
}
