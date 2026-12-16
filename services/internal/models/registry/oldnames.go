package registry

import "encoding/json"

var oldKeys = map[string]string{
	"lift":         "gainAtBudget",
	"liftAtTop":    "gainAtTop",
	"minLift":      "minGainAtBudget",
	"minLiftAtTop": "minGainAtTop",
}

var oldMeasures = map[string]string{"lift": "gainAtBudget", "liftAtTop": "gainAtTop"}

func RenameOldKeys(raw []byte) []byte {
	var v any
	if len(raw) == 0 || json.Unmarshal(raw, &v) != nil {
		return raw
	}
	out, err := json.Marshal(renameIn(v))
	if err != nil {
		return raw
	}
	return out
}

func renameIn(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			if name, ok := oldKeys[k]; ok {
				k = name
			}
			if s, ok := val.(string); ok && k == "measure" && oldMeasures[s] != "" {
				val = oldMeasures[s]
			}
			out[k] = renameIn(val)
		}
		return out
	case []any:
		for i := range t {
			t[i] = renameIn(t[i])
		}
	}
	return v
}
