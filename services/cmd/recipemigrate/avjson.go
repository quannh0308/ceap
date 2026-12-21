package main

import (
	"encoding/json"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

func itemJSON(item map[string]types.AttributeValue) (json.RawMessage, error) {
	out := map[string]any{}
	for k, v := range item {
		out[k] = encodeAV(v)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("encode an item: %w", err)
	}
	return raw, nil
}

func encodeAV(av types.AttributeValue) map[string]any {
	switch v := av.(type) {
	case *types.AttributeValueMemberS:
		return map[string]any{"S": v.Value}
	case *types.AttributeValueMemberN:
		return map[string]any{"N": v.Value}
	case *types.AttributeValueMemberBOOL:
		return map[string]any{"BOOL": v.Value}
	case *types.AttributeValueMemberNULL:
		return map[string]any{"NULL": true}
	case *types.AttributeValueMemberSS:
		return map[string]any{"SS": v.Value}
	case *types.AttributeValueMemberNS:
		return map[string]any{"NS": v.Value}
	case *types.AttributeValueMemberB:
		return map[string]any{"B": v.Value}
	case *types.AttributeValueMemberL:
		list := make([]any, len(v.Value))
		for i, x := range v.Value {
			list[i] = encodeAV(x)
		}
		return map[string]any{"L": list}
	case *types.AttributeValueMemberM:
		m := map[string]any{}
		for k, x := range v.Value {
			m[k] = encodeAV(x)
		}
		return map[string]any{"M": m}
	}
	return map[string]any{"NULL": true}
}

type rawAV struct {
	S    *string                    `json:"S"`
	N    *string                    `json:"N"`
	BOOL *bool                      `json:"BOOL"`
	NULL *bool                      `json:"NULL"`
	SS   []string                   `json:"SS"`
	NS   []string                   `json:"NS"`
	B    []byte                     `json:"B"`
	L    []json.RawMessage          `json:"L"`
	M    map[string]json.RawMessage `json:"M"`
}

func jsonItem(raw json.RawMessage) (map[string]types.AttributeValue, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil, fmt.Errorf("decode an item: %w", err)
	}
	out := map[string]types.AttributeValue{}
	for k, v := range top {
		av, err := decodeAV(v)
		if err != nil {
			return nil, err
		}
		out[k] = av
	}
	return out, nil
}

func decodeAV(raw json.RawMessage) (types.AttributeValue, error) {
	var r rawAV
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("decode a value: %w", err)
	}
	switch {
	case r.S != nil:
		return &types.AttributeValueMemberS{Value: *r.S}, nil
	case r.N != nil:
		return &types.AttributeValueMemberN{Value: *r.N}, nil
	case r.BOOL != nil:
		return &types.AttributeValueMemberBOOL{Value: *r.BOOL}, nil
	case r.SS != nil:
		return &types.AttributeValueMemberSS{Value: r.SS}, nil
	case r.NS != nil:
		return &types.AttributeValueMemberNS{Value: r.NS}, nil
	case r.B != nil:
		return &types.AttributeValueMemberB{Value: r.B}, nil
	case r.L != nil:
		list := make([]types.AttributeValue, len(r.L))
		for i, x := range r.L {
			av, err := decodeAV(x)
			if err != nil {
				return nil, err
			}
			list[i] = av
		}
		return &types.AttributeValueMemberL{Value: list}, nil
	case r.M != nil:
		m := map[string]types.AttributeValue{}
		for k, x := range r.M {
			av, err := decodeAV(x)
			if err != nil {
				return nil, err
			}
			m[k] = av
		}
		return &types.AttributeValueMemberM{Value: m}, nil
	}
	return &types.AttributeValueMemberNULL{Value: true}, nil
}
