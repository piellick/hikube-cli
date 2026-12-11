package params

import (
	"encoding/json"

	"github.com/piellick/hikube-cli/internal/apimodel"
	"github.com/piellick/hikube-cli/internal/ojson"
)

// maxSkeletonDepth guards against recursive schemas.
const maxSkeletonDepth = 12

// Skeleton returns a sample value with the shape of the schema: empty
// strings, zeros, one element per list and one "KeyName" entry per map, as
// `aws ... --generate-cli-skeleton` prints.
func Skeleton(s *apimodel.Schema) any {
	return skeleton(s, 0, false)
}

// InputSkeleton returns the skeleton of an operation's input, keyed by API
// parameter names. It is the document --cli-input-json and --cli-input-yaml
// accept.
func InputSkeleton(op *apimodel.Operation) *ojson.Map {
	m := ojson.NewMap()
	for _, p := range op.Params {
		m.Set(p.Name, skeleton(p.Schema, 0, true))
	}
	return m
}

func skeleton(s *apimodel.Schema, depth int, input bool) any {
	if depth > maxSkeletonDepth {
		return nil
	}
	switch s.Kind() {
	case apimodel.KindStructure:
		m := ojson.NewMap()
		for _, p := range s.Properties {
			if input && p.Schema.ReadOnly {
				continue
			}
			m.Set(p.Name, skeleton(p.Schema, depth+1, input))
		}
		return m
	case apimodel.KindMap:
		m := ojson.NewMap()
		m.Set("KeyName", skeleton(s.AdditionalProperties, depth+1, input))
		return m
	case apimodel.KindList:
		return []any{skeleton(s.Items, depth+1, input)}
	case apimodel.KindString:
		if s.IsInt64String() {
			return "0"
		}
		return ""
	case apimodel.KindInteger:
		return json.Number("0")
	case apimodel.KindNumber:
		return json.Number("0.0")
	case apimodel.KindBoolean:
		return true
	}
	return ojson.NewMap()
}
